//go:build !windows

package module

import (
	"fmt"
	"os"

	"github.com/Matthew-Eucaristo/decruft/internal/size"
)

// identity is a directory's device and inode, so a folder replaced between
// scan and apply is not mistaken for the one the user saw.
func identity(path string) string {
	fi, err := os.Lstat(path)
	if err != nil {
		return "missing"
	}
	dev, ino := size.Identity(fi)
	return fmt.Sprintf("%d:%d:%v", dev, ino, fi.Mode().Type())
}
