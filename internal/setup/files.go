package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

// ManifestName is the file in our state directory that records what setup
// wrote, so uninstall can put every file back.
const ManifestName = "setup.json"

// Manifest lists the files setup has changed.
type Manifest struct {
	Version int      `json:"version"`
	Files   []Record `json:"files"`
}

// Record is one changed file.
type Record struct {
	Tool string `json:"tool"`
	Path string `json:"path"` // the real file, links resolved
	// Existed says the file was there before our first change.
	Existed bool `json:"existed"`
	// Exact says Base (or, when the file did not exist, its absence) is
	// precisely this file without our hooks, as of the last time we wrote
	// it. Then an untouched file can be put back byte for byte.
	Exact bool   `json:"exact"`
	Base  string `json:"base,omitempty"`
	// Backups are all the copies we made that may still be on disk.
	Backups []string `json:"backups,omitempty"`
	// MadeDir is the topmost directory we had to create for the file.
	MadeDir string `json:"made_dir,omitempty"`
	// Wrote is the fingerprint of the bytes we last wrote.
	Wrote string `json:"wrote"`
	Time  string `json:"time"`
}

// LoadManifest reads the manifest. A missing or damaged one is an empty one:
// uninstall then takes our hooks out of the file by hand instead of
// restoring a backup. damaged reports the second case.
func LoadManifest(path string) (m Manifest, damaged bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{Version: 1}, false
	}
	if json.Unmarshal(data, &m) != nil || m.Version != 1 {
		return Manifest{Version: 1}, true
	}
	return m, false
}

func (m *Manifest) find(real string) *Record {
	for i := range m.Files {
		if sameFile(m.Files[i].Path, real) {
			return &m.Files[i]
		}
	}
	return nil
}

func (m *Manifest) drop(real string) {
	var keep []Record
	for _, r := range m.Files {
		if !sameFile(r.Path, real) {
			keep = append(keep, r)
		}
	}
	m.Files = keep
}

func (m *Manifest) save(path string) error {
	if len(m.Files) == 0 {
		err := os.Remove(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'), 0o600)
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b) || (isWindows && equalFold(filepath.Clean(a), filepath.Clean(b)))
}

func equalFold(a, b string) bool { return bytes.EqualFold([]byte(a), []byte(b)) }

// sameFile reports whether a recorded path and a resolved one name the same
// file. The record may hold another spelling of it (through a link, or a
// Windows short name), so it is resolved again before it is given up on.
func sameFile(recorded, real string) bool {
	return samePath(recorded, real) || samePath(realPath(recorded), real)
}

// within reports whether dir is top or a folder inside it. Uninstall takes
// away only the folders setup created, and this is what holds it to them.
func within(dir, top string) bool {
	if top == "" {
		return false
	}
	dir, top = filepath.Clean(dir), filepath.Clean(top)
	if samePath(dir, top) {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(top, sep) {
		top += sep
	}
	return len(dir) > len(top) && samePath(dir[:len(top)], top)
}

// fingerprint tells whether a file is still the bytes we wrote. It is not a
// security check, only change detection, so no cryptographic hash is needed
// (and none is linked into the binary).
func fingerprint(b []byte) string {
	h := fnv.New64a()
	h.Write(b)
	return fmt.Sprintf("%016x-%d", h.Sum64(), len(b))
}

// realPath follows links, so a settings file that is a link into a dotfiles
// folder is edited in place and stays a link.
//
// The file, and folders above it, may not exist yet. Then the deepest part
// that does exist is resolved and the rest is kept as written, so the path
// comes out the same before the file is created and after: the record setup
// writes and the lookup uninstall does must agree.
func realPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	rest := ""
	for p := abs; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return abs
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func readIfThere(path string) (data []byte, existed bool, err error) {
	data, err = os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// writeAtomic replaces a file in one step: readers see the old bytes or the
// new ones, never half of each.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err == nil {
		err = ipc.RenameFS(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// Change is one file setup wants to write.
type Change struct {
	Tool    string
	Path    string // as the user knows it
	Real    string // links resolved
	Existed bool
	Before  []byte
	After   []byte
	// Err says why this file cannot be edited; then nothing is written.
	Err error
}

// Changed reports whether there is anything to write.
func (c Change) Changed() bool {
	return c.Err == nil && (!c.Existed || !bytes.Equal(c.Before, c.After))
}

// PlanInstall works out what adding our hooks to a Claude Code settings file
// would write. It changes nothing.
func PlanInstall(path string, o HookOptions) Change {
	c := Change{Tool: "Claude Code", Path: path, Real: realPath(path)}
	c.Before, c.Existed, c.Err = readIfThere(c.Real)
	if c.Err != nil {
		return c
	}
	out, changed, err := Merge(c.Before, o)
	if err != nil {
		c.Err = err
		return c
	}
	c.After = out
	if !changed {
		c.After = c.Before
	}
	return c
}

// backupName picks a fresh name next to the file, with the time in it.
func backupName(real string, now time.Time) string {
	base := real + "." + brand.Name + "-backup-" + now.Format("20060102-150405")
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// makeDirs creates the directory for a new file and returns the topmost
// directory it had to create ("" when all were there).
func makeDirs(dir string) (made string, err error) {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		}
		made = d
		if filepath.Dir(d) == d {
			break
		}
	}
	if made == "" {
		return "", nil
	}
	return made, os.MkdirAll(dir, 0o700)
}

// Install writes a planned change: first a backup of the file as it is, then
// the record of what is about to be done, then the file itself. It returns
// the backup it made, if it made one.
func Install(c Change, manifestPath string, now time.Time) (backup string, err error) {
	if c.Err != nil {
		return "", c.Err
	}
	if !c.Changed() {
		return "", nil
	}
	cur, existed, err := readIfThere(c.Real)
	if err != nil {
		return "", err
	}
	if existed != c.Existed || !bytes.Equal(cur, c.Before) {
		return "", errors.New("the file changed while this was being decided; nothing was written. Run setup again")
	}
	m, _ := LoadManifest(manifestPath)
	rec := m.find(c.Real)
	if rec == nil {
		m.Files = append(m.Files, Record{Tool: c.Tool, Path: c.Real, Existed: existed, Exact: true})
		rec = &m.Files[len(m.Files)-1]
	} else if existed && fingerprint(cur) == rec.Wrote {
		// Still exactly what we wrote last time: the backup from then stands.
		existed = false // no new backup below
	} else {
		rec.Existed = existed
		rec.Exact = true
		rec.Base = ""
	}
	mode := os.FileMode(0o600)
	if existed {
		if fi, err := os.Stat(c.Real); err == nil {
			mode = fi.Mode().Perm()
		}
		backup = backupName(c.Real, now)
		if err := writeExclusive(backup, cur, mode); err != nil {
			return "", fmt.Errorf("could not write the backup, so nothing was changed: %w", err)
		}
		rec.Backups = append(rec.Backups, backup)
		// A file that already held hooks of ours (the record was lost, or the
		// user edited the file after an earlier setup) is not a clean
		// original; uninstall will then take our hooks out by hand.
		rec.Exact = !oursIn(c.Real, cur)
		if rec.Exact {
			rec.Base = backup
		}
	} else if c.Existed {
		if fi, err := os.Stat(c.Real); err == nil {
			mode = fi.Mode().Perm()
		}
	} else {
		made, err := makeDirs(filepath.Dir(c.Real))
		if err != nil {
			return "", err
		}
		if made != "" && rec.MadeDir == "" {
			rec.MadeDir = made
		}
	}
	rec.Wrote = fingerprint(c.After)
	rec.Time = now.Format(time.RFC3339)
	if err := m.save(manifestPath); err != nil {
		return backup, fmt.Errorf("could not record the change, so nothing was changed: %w", err)
	}
	if err := writeAtomic(c.Real, c.After, mode); err != nil {
		return backup, err
	}
	return backup, nil
}

func writeExclusive(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Removal is what uninstall will do to one file.
type Removal struct {
	Tool   string
	Path   string
	Real   string
	Before []byte
	After  []byte
	// Exact: the file is still what setup wrote, so the original comes back
	// byte for byte (Delete when there was no file before).
	Exact  bool
	Delete bool
	// Nothing: there is nothing of ours in the file.
	Nothing bool
	Backups []string
	madeDir string
	Err     error
}

// PlanUninstall works out how to take what is ours out of a file: our hooks
// out of a Claude Code settings file, our block out of a rules file. It
// changes nothing.
func PlanUninstall(path string, m Manifest) Removal {
	r := Removal{Tool: "Claude Code", Path: path, Real: realPath(path)}
	rec := m.find(r.Real)
	if rec != nil {
		r.Backups = append([]string{}, rec.Backups...)
		if rec.MadeDir != "" {
			r.madeDir = realPath(rec.MadeDir) // the same spelling as r.Real
		}
		r.Tool = rec.Tool
	}
	cur, existed, err := readIfThere(r.Real)
	if err != nil {
		r.Err = err
		return r
	}
	if !existed {
		r.Nothing = true
		return r
	}
	r.Before = cur
	if rec != nil && rec.Exact && fingerprint(cur) == rec.Wrote {
		if !rec.Existed {
			r.Exact, r.Delete = true, true
			return r
		}
		if base, err := os.ReadFile(rec.Base); err == nil {
			r.Exact, r.After = true, base
			return r
		}
	}
	out, changed, err := removeFrom(r.Real, cur)
	if err != nil {
		r.Err = err
		return r
	}
	if !changed {
		r.Nothing = true
		r.After = cur
		return r
	}
	r.After = out
	// A rules file that held nothing but our block goes with it.
	if isRulesPath(r.Real) && len(bytes.TrimSpace(out)) == 0 && rec != nil && !rec.Existed {
		r.Delete = true
	}
	return r
}

// Uninstall carries out a planned removal and forgets the file.
func Uninstall(r Removal, manifestPath string) error {
	if r.Err != nil {
		return r.Err
	}
	m, _ := LoadManifest(manifestPath)
	if !r.Nothing {
		cur, existed, err := readIfThere(r.Real)
		if err != nil {
			return err
		}
		if !existed || !bytes.Equal(cur, r.Before) {
			return errors.New("the file changed while this was being decided; nothing was written. Run uninstall again")
		}
		if r.Delete {
			if err := os.Remove(r.Real); err != nil {
				return err
			}
			// Take away the directories we created, if nothing else moved in.
			for d := filepath.Dir(r.Real); within(d, r.madeDir); d = filepath.Dir(d) {
				if os.Remove(d) != nil || filepath.Dir(d) == d {
					break
				}
			}
		} else {
			mode := os.FileMode(0o600)
			if fi, err := os.Stat(r.Real); err == nil {
				mode = fi.Mode().Perm()
			}
			if err := writeAtomic(r.Real, r.After, mode); err != nil {
				return err
			}
		}
		if r.Exact {
			// The original is back in place; our copies of it are litter now.
			for _, b := range r.Backups {
				os.Remove(b)
			}
		}
	}
	m.drop(r.Real)
	return m.save(manifestPath)
}
