//go:build windows

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const csidlPersonal = 0x0005 // User Documents folder

func defaultOSArchiveDir() string {
	shell32 := syscall.NewLazyDLL("shell32.dll")
	shGetFolderPathW := shell32.NewProc("SHGetFolderPathW")
	if shGetFolderPathW.Find() == nil {
		var buf [syscall.MAX_PATH]uint16
		r1, _, _ := shGetFolderPathW.Call(
			0,
			csidlPersonal,
			0,
			0,
			uintptr(unsafe.Pointer(&buf[0])),
		)
		if r1 == 0 {
			if docs := syscall.UTF16ToString(buf[:]); docs != "" {
				return filepath.Join(docs, "SekaiLab_MC")
			}
		}
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Documents", "SekaiLab_MC")
	}
	return filepath.Join(DefaultDataDir(), "archive")
}
