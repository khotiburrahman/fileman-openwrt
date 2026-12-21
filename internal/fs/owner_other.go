//go:build windows

package fsops

import "os"

func ownerOf(info os.FileInfo) string {
	return "-:-"
}