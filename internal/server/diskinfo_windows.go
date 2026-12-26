//go:build windows

package server

import "golang.org/x/sys/windows"

func platformAvailableDiskBytes(path string) (uint64, bool) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var freeAvailable, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(pathPtr, &freeAvailable, &total, &totalFree); err != nil {
		return 0, false
	}
	return freeAvailable, true
}
