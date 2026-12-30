//go:build !windows

package api

func nativePickDB(initialDir string) (string, error)  { return "", nil }
func nativePickDir(initialDir string) (string, error) { return "", nil }
