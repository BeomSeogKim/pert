package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// FileDigest is the J20 digest of one file: "sha256:" and 64 lowercase hex
// digits of the SHA-256 of b.
func FileDigest(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

// TreeDigest is the J20 tree digest. files maps each file's PATH (logical
// path or relative path, as J20 says; the caller chooses) to its FileDigest.
// The digest is the FileDigest of the lines "file DIGEST PATH", each ended
// by LF and sorted bytewise; an empty tree gives the digest of no bytes.
func TreeDigest(files map[string]string) string {
	lines := make([]string, 0, len(files))
	for path, d := range files {
		lines = append(lines, "file "+d+" "+path+"\n")
	}
	sort.Strings(lines) // Go compares strings bytewise
	return FileDigest([]byte(strings.Join(lines, "")))
}
