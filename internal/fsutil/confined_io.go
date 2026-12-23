package fsutil

import (
	"os"
	"path/filepath"
)

// ReadFileConfined reads a file under root using Confine's path policy. The rooted
// read also prevents a replaced target or intermediate link from escaping root.
func ReadFileConfined(root, rel string) ([]byte, error) {
	dir, name, err := openConfinedRoot(root, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()

	return dir.ReadFile(name)
}

// StatConfined returns file information under root using Confine's path policy
// and a rooted stat that cannot follow a replaced link outside root.
func StatConfined(root, rel string) (os.FileInfo, error) {
	dir, name, err := openConfinedRoot(root, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()

	return dir.Stat(name)
}

func openConfinedRoot(root, rel string) (*os.Root, string, error) {
	realRoot, target, err := confinedPath(root, rel)
	if err != nil {
		return nil, "", err
	}

	name, err := filepath.Rel(realRoot, target)
	if err != nil {
		return nil, "", err
	}

	dir, err := os.OpenRoot(realRoot)

	return dir, name, err
}
