package node

import "golang.org/x/sys/windows"

// MoveFile (unlike os.Rename) never replaces an existing file, and also
// works on portable Windows volumes that do not support hard links.
func publishFile(tmp, target string) error {
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}
