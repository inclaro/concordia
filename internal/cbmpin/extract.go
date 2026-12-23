package cbmpin

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

type entryExtractor struct {
	dst   io.Writer
	want  string
	found bool
}

// entryName gives the clean name of an archive entry. An entry that is an absolute path, has a drive letter, or
// has a `..` element is refused: a release archive has no such entry. Both `/` and `\` separate the elements.
func entryName(name string) (string, error) {
	unified := strings.ReplaceAll(name, "\\", "/")

	unsafe := unified == "" || strings.HasPrefix(unified, "/") || (len(unified) > 1 && unified[1] == ':')

	for part := range strings.SplitSeq(unified, "/") {
		if part == ".." {
			unsafe = true
		}
	}

	if unsafe {
		return "", fmt.Errorf("the archive has an entry with an unsafe path: %q", name)
	}

	return path.Clean(unified), nil
}

// archiveError gives the error of an archive reader. The readers of the standard library can refuse an
// entry with an insecure path themselves (GODEBUG); that is the same refusal as entryName.
func archiveError(err, insecure error) error {
	if errors.Is(err, insecure) {
		return fmt.Errorf("the archive has an entry with an unsafe path: %w", err)
	}

	return fmt.Errorf("the archive is not valid: %w", err)
}

// copyFromTarGz writes the content of the entry `want` of a .tar.gz archive to dst. The archive must hold the
// entry once, as a regular file. The names of all entries are checked.
func copyFromTarGz(archive *os.File, want string, dst io.Writer) error {
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("cannot read the archive: %w", err)
	}

	gz, err := gzip.NewReader(archive)
	if err != nil {
		return fmt.Errorf("the archive is not valid: %w", err)
	}

	defer func() { _ = gz.Close() }()

	ext := entryExtractor{want: want, dst: dst}

	return ext.copyTar(tar.NewReader(gz))
}

// copyFromZip writes the content of the entry `want` of a .zip archive to dst. The rules are those of copyFromTarGz.
func copyFromZip(archive *os.File, want string, dst io.Writer) error {
	info, err := archive.Stat()
	if err != nil {
		return fmt.Errorf("cannot read the archive: %w", err)
	}

	reader, err := zip.NewReader(archive, info.Size())
	if err != nil {
		return archiveError(err, zip.ErrInsecurePath)
	}

	ext := entryExtractor{want: want, dst: dst}

	for _, file := range reader.File {
		copyContent := func(out io.Writer) error { return copyZipEntry(file, out) }
		if err := ext.handleEntry(file.Name, file.Mode().IsRegular(), copyContent); err != nil {
			return err
		}
	}

	return ext.finish()
}

func (e *entryExtractor) matches(rawName string) (bool, error) {
	name, err := entryName(rawName)
	if err != nil {
		return false, err
	}

	return name == e.want, nil
}

func (e *entryExtractor) claim(isRegular bool) error {
	if e.found || !isRegular {
		return fmt.Errorf("the entry %s is not one regular file", e.want)
	}

	e.found = true

	return nil
}

func (e *entryExtractor) finish() error {
	if !e.found {
		return fmt.Errorf("the archive has no entry %s", e.want)
	}

	return nil
}

func (e *entryExtractor) copyTar(reader *tar.Reader) error {
	copyContent := func(out io.Writer) error { return copyLimited(out, reader, maxBinaryBytes) }

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return e.finish()
		}

		if err != nil {
			return archiveError(err, tar.ErrInsecurePath)
		}

		if err := e.handleEntry(header.Name, header.Typeflag == tar.TypeReg, copyContent); err != nil {
			return err
		}
	}
}

func (e *entryExtractor) handleEntry(rawName string, isRegular bool, copyContent func(io.Writer) error) error {
	matched, err := e.matches(rawName)
	if err != nil || !matched {
		return err
	}

	if err := e.claim(isRegular); err != nil {
		return err
	}

	if err := copyContent(e.dst); err != nil {
		return fmt.Errorf("cannot extract %s: %w", e.want, err)
	}

	return nil
}

// copyZipEntry writes the content of one entry of a zip archive to dst.
func copyZipEntry(file *zip.File, dst io.Writer) error {
	content, err := file.Open()
	if err != nil {
		return err
	}

	defer func() { _ = content.Close() }()

	return copyLimited(dst, content, maxBinaryBytes)
}
