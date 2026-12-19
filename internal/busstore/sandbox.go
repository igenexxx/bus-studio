package busstore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SanitizeFilename strictly rejects path traversal ("..", "/", "\", NUL) and enforces a safe basename.
func SanitizeFilename(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" || strings.Contains(n, "..") || strings.ContainsAny(n, `/\`) || strings.ContainsRune(n, '\x00') {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	var sb strings.Builder
	for _, r := range n {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	out := sb.String()
	if out == "" || out == "." || out == ".." {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out, nil
}

func atomicWriteFile(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fmt.Errorf("busstore: mkdir %s: %w", filepath.Dir(dst), err)
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("busstore: write temp %s: %w", tmp, err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("busstore: chmod temp %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("busstore: rename %s: %w", dst, err)
	}
	return nil
}
