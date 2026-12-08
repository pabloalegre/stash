package fsutil

import (
	"path/filepath"
	"strings"
)

// nasSystemDirs are folders that NAS systems create inside shared folders
// for their own use: thumbnails, recycle bins and snapshots. They never hold
// user content.
var nasSystemDirs = map[string]struct{}{
	"@eaDir":             {}, // Synology indexing thumbnails and metadata
	"#recycle":           {}, // Synology recycle bin
	"#snapshot":          {}, // Synology snapshots
	"@Recycle":           {}, // QNAP recycle bin
	"@Recently-Snapshot": {}, // QNAP snapshots
	".@__thumb":          {}, // QNAP thumbnails
}

// IsNASSystemPath reports whether path is, or is inside, a folder that a NAS
// creates for its own use, such as Synology's @eaDir or #recycle.
func IsNASSystemPath(path string) bool {
	for _, part := range strings.FieldsFunc(filepath.ToSlash(path), func(r rune) bool { return r == '/' }) {
		if _, ok := nasSystemDirs[part]; ok {
			return true
		}
	}
	return false
}
