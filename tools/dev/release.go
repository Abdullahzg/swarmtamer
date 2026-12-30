package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// releaseTargets are the platforms a release is built for.
var releaseTargets = []struct{ goos, goarch string }{
	{"windows", "amd64"}, {"windows", "arm64"},
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
}

// archiveTime is stamped on every file inside an archive, so building the
// same source twice gives the same checksums.
var archiveTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// ArchiveName is the release file for one platform. The install scripts
// build the same name.
func archiveName(version, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("%s_%s_%s_%s%s", name, version, goos, goarch, ext)
}

// release cross-compiles the main binary for every target into dist/, one
// archive each, plus checksums.txt in the format of sha256sum. With only=
// "os/arch,..." it builds just those (the install tests use that).
func release(root string, args []string) int {
	dist := filepath.Join(root, "dist")
	only := map[string]bool{}
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--out="):
			dist = strings.TrimPrefix(a, "--out=")
		case strings.HasPrefix(a, "--only="):
			for _, t := range strings.Split(strings.TrimPrefix(a, "--only="), ",") {
				only[t] = true
			}
		default:
			fmt.Fprintln(os.Stderr, "usage: release [--out=DIR] [--only=os/arch,...]")
			return 2
		}
	}
	if err := os.RemoveAll(dist); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	work := filepath.Join(dist, ".build")
	if err := os.MkdirAll(work, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(work)

	extra := []string{"LICENSE"}
	if _, err := os.Stat(filepath.Join(root, "README.md")); err == nil {
		extra = append(extra, "README.md")
	}
	var sums []string
	for _, t := range releaseTargets {
		if len(only) > 0 && !only[t.goos+"/"+t.goarch] {
			continue
		}
		bin := name
		if t.goos == "windows" {
			bin += ".exe"
		}
		out := filepath.Join(work, t.goos+"_"+t.goarch, bin)
		env := []string{"GOOS=" + t.goos, "GOARCH=" + t.goarch, "CGO_ENABLED=0"}
		if code := sh(env, "go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, "./cmd/"+name); code != 0 {
			return code
		}
		files := []archiveFile{{bin, out, 0o755}}
		for _, e := range extra {
			files = append(files, archiveFile{e, filepath.Join(root, e), 0o644})
		}
		arc := filepath.Join(dist, archiveName(brand.Version, t.goos, t.goarch))
		var err error
		if t.goos == "windows" {
			err = writeZip(arc, files)
		} else {
			err = writeTarGz(arc, files)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		sum, err := sha256File(arc)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		sums = append(sums, sum+"  "+filepath.Base(arc))
		fi, _ := os.Stat(arc)
		fmt.Printf("%s  %7d KB\n", filepath.Base(arc), fi.Size()/1024)
	}
	if len(sums) == 0 {
		fmt.Fprintln(os.Stderr, "no target matched")
		return 2
	}
	sort.Slice(sums, func(i, j int) bool { return sums[i][66:] < sums[j][66:] })
	if err := os.WriteFile(filepath.Join(dist, "checksums.txt"), []byte(strings.Join(sums, "\n")+"\n"), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("checksums.txt  (%d archives in %s)\n", len(sums), dist)
	return 0
}

type archiveFile struct {
	name string // name inside the archive
	path string
	mode os.FileMode
}

func writeZip(path string, files []archiveFile) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, a := range files {
		data, err := os.ReadFile(a.path)
		if err != nil {
			f.Close()
			return err
		}
		h := &zip.FileHeader{Name: a.name, Method: zip.Deflate, Modified: archiveTime}
		h.SetMode(a.mode)
		w, err := zw.CreateHeader(h)
		if err == nil {
			_, err = w.Write(data)
		}
		if err != nil {
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func writeTarGz(path string, files []archiveFile) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	gz, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	gz.ModTime = archiveTime
	tw := tar.NewWriter(gz)
	for _, a := range files {
		data, err := os.ReadFile(a.path)
		if err != nil {
			f.Close()
			return err
		}
		h := &tar.Header{Name: a.name, Mode: int64(a.mode), Size: int64(len(data)), ModTime: archiveTime, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err = tw.WriteHeader(h); err == nil {
			_, err = tw.Write(data)
		}
		if err != nil {
			f.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
