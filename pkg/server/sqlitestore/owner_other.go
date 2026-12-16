//go:build !unix

package sqlitestore

import "os"

// ownedByMe: Unix permission bits mean little elsewhere (Windows), so
// nothing is changed there.
func ownedByMe(os.FileInfo) bool { return false }
