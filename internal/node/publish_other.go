//go:build !windows

package node

import "os"

// Publish a verified file without clobbering a concurrent writer. The caller
// removes the temporary name on either success or failure.
func publishFile(tmp, target string) error {
	return os.Link(tmp, target)
}
