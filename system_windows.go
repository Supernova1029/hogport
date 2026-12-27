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

	getExtendedTcpTable       = iphlpapi.NewProc("GetExtendedTcpTable")
	queryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	readProcessMemory         = kernel32.NewProc("ReadProcessMemory")
	ntQueryInformationProcess = ntdll.NewProc("NtQueryInformationProcess")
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
	windows := strings.ToLower(filepath.Clean(os.Getenv("SystemRoot"))) + `\`
	p.system = pid <= 4 || strings.HasPrefix(strings.ToLower(p.path), windows)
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

func reservedRange(port int) (from, to int, found bool) {
	return parseReserved(output("netsh", "interface", "ipv4", "show", "excludedportrange", "protocol=tcp"), port)
}
