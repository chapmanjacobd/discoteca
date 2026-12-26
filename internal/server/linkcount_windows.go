//go:build windows

package server

import "os"

func platformLinkCount(info os.FileInfo) (uint64, bool) {
	_ = info
	return 0, false
}
