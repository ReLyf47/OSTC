package transfer

import (
	"errors"
	"io"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var ntQueryInformationFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationFile")

const smallBufferSize = 256 << 10

// A missing or inconclusive metadata query always selects CopyFileExW.
// Check the already-open handle so the stream query and data read use one file.
func plainNTFS(src windows.Handle) bool {
	var fs [16]uint16
	if windows.GetVolumeInformationByHandle(src, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) != nil || windows.UTF16ToString(fs[:]) != "NTFS" {
		return false
	}
	// FILE_STREAM_INFO must contain exactly one unnamed data stream.
	var streams struct {
		next, length    uint32
		size, allocated int64
		name            [16]uint16
	}
	if windows.GetFileInformationByHandleEx(src, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&streams)), uint32(unsafe.Sizeof(streams))) != nil ||
		streams.next != 0 || streams.length != 14 || windows.UTF16ToString(streams.name[:7]) != "::$DATA" {
		return false
	}
	// Extended attributes are separate from alternate data streams.
	const fileEaInformation = 7
	var status [2]uintptr // IO_STATUS_BLOCK
	var eaSize uint32
	ret, _, _ := ntQueryInformationFile.Call(uintptr(src), uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&eaSize)), unsafe.Sizeof(eaSize), fileEaInformation)
	return ret == 0 && eaSize == 0
}

// trySmallFile owns the operation once it returns handled=true. In particular,
// a destination error must never trigger a second copy or overwrite a conflict.
func trySmallFile(a, b *uint16, size int64, buf *[]byte) (handled bool, err error) {
	src, e := windows.CreateFile(a, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return false, nil
	}
	defer windows.CloseHandle(src)
	var stat windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(src, &stat) != nil {
		return false, nil
	}
	if stat.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return true, os.ErrInvalid
	}
	if stat.FileAttributes != windows.FILE_ATTRIBUTE_ARCHIVE || stat.FileSizeHigh != 0 || int64(stat.FileSizeLow) != size || !plainNTFS(src) {
		return false, nil
	}
	if len(*buf) < int(size) {
		*buf = make([]byte, smallBufferSize)
	}
	data := (*buf)[:size]
	var n uint32
	if size != 0 {
		if e = windows.ReadFile(src, data, &n, nil); e != nil {
			return true, e
		}
		if int64(n) != size {
			return true, io.ErrUnexpectedEOF
		}
	}
	dst, e := windows.CreateFile(b, windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.CREATE_NEW, stat.FileAttributes, 0)
	if e == windows.ERROR_ALREADY_EXISTS || e == windows.ERROR_FILE_EXISTS {
		return true, os.ErrExist
	}
	if e == windows.ERROR_ACCESS_DENIED {
		// Some destinations grant write access without the DELETE right.
		// No destination handle was created, so let CopyFileExW try.
		return false, nil
	}
	if e != nil {
		return true, e
	}
	if size != 0 {
		e = windows.WriteFile(dst, data, &n, nil)
		if e == nil && int64(n) != size {
			e = io.ErrShortWrite
		}
	}
	if e == nil {
		e = windows.SetFileTime(dst, &stat.CreationTime, &stat.LastAccessTime, &stat.LastWriteTime)
	}
	if e != nil {
		// Mark only this handle's file for deletion, before giving up exclusivity.
		disp := [4]byte{1}
		e = errors.Join(e, windows.SetFileInformationByHandle(dst, windows.FileDispositionInfo, &disp[0], 4))
	}
	return true, errors.Join(e, windows.CloseHandle(dst))
}
