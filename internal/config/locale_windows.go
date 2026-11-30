//go:build windows

package config

import (
	"syscall"
	"unsafe"
)

func detectOSLocale() string {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	proc := k32.NewProc("GetUserDefaultLocaleName")
	if err := proc.Find(); err != nil {
		return ""
	}
	var buf [85]uint16
	r1, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}
