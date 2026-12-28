package main

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	iphlpapi = syscall.NewLazyDLL("iphlpapi.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	getExtendedTcpTable       = iphlpapi.NewProc("GetExtendedTcpTable")
	queryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	readProcessMemory         = kernel32.NewProc("ReadProcessMemory")
	ntQueryInformationProcess = ntdll.NewProc("NtQueryInformationProcess")
	openSCManager             = advapi32.NewProc("OpenSCManagerW")
	openService               = advapi32.NewProc("OpenServiceW")
	closeServiceHandle        = advapi32.NewProc("CloseServiceHandle")
	enumServicesStatusEx      = advapi32.NewProc("EnumServicesStatusExW")
	queryServiceConfig        = advapi32.NewProc("QueryServiceConfigW")
)

const (
	accessTerminate    = 0x0001
	accessReadMemory   = 0x0010
	accessQuery        = 0x0400
	accessQueryLimited = 0x1000
	accessWait         = 0x100000
)

func listeners() ([]listener, error) {
	four, err := tcpTable(syscall.AF_INET)
	if err != nil {
		return nil, err
	}
	six, err := tcpTable(syscall.AF_INET6)
	if err != nil {
		six = nil // IPv6 can be turned off
	}
	return append(readTable(four, false), readTable(six, true)...), nil
}

func tcpTable(family uintptr) ([]byte, error) {
	const listenersWithOwner = 3
	size := uint32(16 << 10)
	for try := 0; try < 5; try++ {
		table := make([]byte, size)
		code, _, _ := getExtendedTcpTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)), 0, family, listenersWithOwner, 0)
		switch syscall.Errno(code) {
		case 0:
			return table, nil
		case syscall.ERROR_INSUFFICIENT_BUFFER:
			size += 4 << 10 // more may be opened in the meantime
		default:
			return nil, syscall.Errno(code)
		}
	}
	return nil, syscall.ERROR_INSUFFICIENT_BUFFER
}

// readTable reads the rows of a table, which starts with their number.
func readTable(table []byte, six bool) []listener {
	// Where the address, port and process are in a row, and its size.
	address, addressSize, port, pid, row := 4, 4, 8, 20, 24
	if six {
		address, addressSize, port, pid, row = 0, 16, 20, 52, 56
	}
	if len(table) < 4 {
		return nil
	}
	var found []listener
	count := int(binary.LittleEndian.Uint32(table))
	for table = table[4:]; count > 0 && len(table) >= row; count-- {
		ip, _ := netip.AddrFromSlice(table[address : address+addressSize])
		found = append(found, listener{
			port:    int(binary.BigEndian.Uint16(table[port:])),
			address: ip,
			pid:     int(binary.LittleEndian.Uint32(table[pid:])),
		})
		table = table[row:]
	}
	return found
}

func inspect(pid int) process {
	p := process{pid: pid}
	if pid <= 0 {
		return p
	}
	p.name, p.parent = nameAndParent(uint32(pid))

	handle, err := syscall.OpenProcess(accessQuery|accessReadMemory, false, uint32(pid))
	if err == nil {
		p.folder, p.command = folderAndCommand(handle)
	} else if handle, err = syscall.OpenProcess(accessQueryLimited, false, uint32(pid)); err != nil {
		p.system = true // or started as administrator, which is as far out of reach
		return p
	}
	defer syscall.CloseHandle(handle)

	path := make([]uint16, 1024)
	size := uint32(len(path))
	if ok, _, _ := queryFullProcessImageName.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&size))); ok != 0 {
		p.path = syscall.UTF16ToString(path[:size])
	}
	p.started = startTime(handle)
	p.system = pid <= 4 || isInWindows(p.path)
	return p
}

func nameAndParent(pid uint32) (string, int) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", 0
	}
	defer syscall.CloseHandle(snapshot)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		if entry.ProcessID == pid {
			name := syscall.UTF16ToString(entry.ExeFile[:])
			if strings.HasSuffix(strings.ToLower(name), ".exe") {
				name = name[:len(name)-4]
			}
			return name, int(entry.ParentProcessID)
		}
	}
	return "", 0
}

func startTime(handle syscall.Handle) time.Time {
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(handle, &created, &exited, &kernel, &user) != nil {
		return time.Time{}
	}
	return time.Unix(0, created.Nanoseconds())
}

// folderAndCommand reads the current folder and the command line from the
// memory of a process. Windows has no other way to ask for the folder. The
// positions are those of 64-bit Windows and haven't changed since Vista.
func folderAndCommand(handle syscall.Handle) (string, string) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return "", ""
	}
	var basic [6]uint64
	status, _, _ := ntQueryInformationProcess.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&basic[0])), unsafe.Sizeof(basic), 0)
	if status != 0 || basic[1] == 0 {
		return "", ""
	}
	pointer, ok := readMemory(handle, basic[1]+0x20, 8)
	if !ok {
		return "", ""
	}
	parameters := binary.LittleEndian.Uint64(pointer)
	folder := readText(handle, parameters+0x38)
	if len(folder) > 3 {
		folder = strings.TrimSuffix(folder, `\`) // but keep C:\
	}
	return folder, readText(handle, parameters+0x70)
}

// readText reads a UNICODE_STRING: its length in bytes, then where it is.
func readText(handle syscall.Handle, address uint64) string {
	header, ok := readMemory(handle, address, 16)
	if !ok {
		return ""
	}
	size := int(binary.LittleEndian.Uint16(header)) &^ 1
	raw, ok := readMemory(handle, binary.LittleEndian.Uint64(header[8:]), size)
	if !ok {
		return ""
	}
	text := make([]uint16, size/2)
	for i := range text {
		text[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return syscall.UTF16ToString(text)
}

func readMemory(handle syscall.Handle, address uint64, size int) ([]byte, bool) {
	if size == 0 || address == 0 {
		return nil, false
	}
	data := make([]byte, size)
	var read uintptr
	ok, _, _ := readProcessMemory.Call(uintptr(handle), uintptr(address), uintptr(unsafe.Pointer(&data[0])), uintptr(size), uintptr(unsafe.Pointer(&read)))
	return data, ok != 0 && read == uintptr(size)
}

// terminate stops a program. Windows can't ask a program without a window to
// stop, so it is always by force. The start time is checked first: the number
// of a program that has ended may belong to a new one.
func terminate(p process, _ bool) error {
	if p.pid <= 4 {
		return errDenied
	}
	handle, err := syscall.OpenProcess(accessTerminate|accessQueryLimited|accessWait, false, uint32(p.pid))
	if err != nil {
		return stopError(err)
	}
	defer syscall.CloseHandle(handle)
	if !p.same(process{pid: p.pid, started: startTime(handle)}) {
		return errGone
	}
	if err := syscall.TerminateProcess(handle, 1); err != nil {
		return stopError(err)
	}
	syscall.WaitForSingleObject(handle, 3000)
	return nil
}

func stopError(err error) error {
	const invalidParameter = syscall.Errno(87) // no process has this number
	switch {
	case errors.Is(err, syscall.ERROR_ACCESS_DENIED):
		return errDenied
	case errors.Is(err, invalidParameter):
		return errGone
	}
	return err
}

// serviceStatus is ENUM_SERVICE_STATUS_PROCESSW.
type serviceStatus struct {
	name, display *uint16
	status        [7]uint32
	pid, flags    uint32
}

// serviceConfig is QUERY_SERVICE_CONFIGW.
type serviceConfig struct {
	kind, start, errorControl uint32
	command, group            *uint16
	tag                       uint32
	dependencies, user, title *uint16
}

// serviceOf returns the Windows service that a program is, if it is one.
// Services that are a part of Windows don't count: they shouldn't be stopped.
func serviceOf(p process) string {
	const connectAndList = 0x1 | 0x4
	manager, _, _ := openSCManager.Call(0, 0, connectAndList)
	if manager == 0 {
		return ""
	}
	defer closeServiceHandle.Call(manager)

	const (
		programs = 0x30 // not drivers
		running  = 0x1
	)
	var size, count uint32
	var table []uint64 // for its alignment
	for try := 0; ; try++ {
		var first unsafe.Pointer
		if len(table) > 0 {
			first = unsafe.Pointer(&table[0])
		}
		var resume uint32
		ok, _, err := enumServicesStatusEx.Call(manager, 0, programs, running, uintptr(first), uintptr(len(table)*8),
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&resume)), 0)
		if ok != 0 {
			break
		}
		if err != syscall.ERROR_MORE_DATA || try == 5 {
			return ""
		}
		table = make([]uint64, len(table)+int(size)/8+128) // size is what is still missing
	}
	if count == 0 {
		return ""
	}
	for _, one := range unsafe.Slice((*serviceStatus)(unsafe.Pointer(&table[0])), count) {
		if one.pid == 0 || int(one.pid) != p.pid && int(one.pid) != p.parent {
			continue
		}
		path := servicePath(manager, one.name)
		if path == "" || isInWindows(path) {
			continue
		}
		// Some services start the program that does the work, like PostgreSQL.
		// Others start programs of their own, which come from somewhere else.
		if int(one.pid) == p.pid || p.path == "" || strings.EqualFold(filepath.Dir(p.path), filepath.Dir(path)) {
			return textAt(one.name)
		}
	}
	return ""
}

// servicePath returns the program that a service runs.
func servicePath(manager uintptr, name *uint16) string {
	const queryConfig = 0x1
	service, _, _ := openService.Call(manager, uintptr(unsafe.Pointer(name)), queryConfig)
	if service == 0 {
		return ""
	}
	defer closeServiceHandle.Call(service)
	buffer := make([]uint64, 1024) // 8 KB, the most that Windows accepts
	var size uint32
	if ok, _, _ := queryServiceConfig.Call(service, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)*8), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return ""
	}
	return programIn(textAt((*serviceConfig)(unsafe.Pointer(&buffer[0])).command))
}

func textAt(text *uint16) string {
	if text == nil {
		return ""
	}
	size := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(text), 2*size)) != 0 {
		size++
	}
	return syscall.UTF16ToString(unsafe.Slice(text, size))
}

// isInWindows reports whether a program is in the folder of Windows.
func isInWindows(path string) bool {
	windows := strings.ToLower(filepath.Clean(os.Getenv("SystemRoot"))) + `\`
	return strings.HasPrefix(strings.ToLower(path), windows)
}

func reservedRange(port int) (from, to int, found bool) {
	return parseReserved(output("netsh", "interface", "ipv4", "show", "excludedportrange", "protocol=tcp"), port)
}
