//go:build windows

package sample

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modkernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procK32GetPerformanceInfo = modkernel32.NewProc("K32GetPerformanceInfo")
)

// performanceInformation mirrors PERFORMANCE_INFORMATION. It is system-wide,
// unlike GlobalMemoryStatusEx which reports a job's limits when called from
// inside a Job Object.
type performanceInformation struct {
	Cb                uint32
	CommitTotal       uintptr
	CommitLimit       uintptr
	CommitPeak        uintptr
	PhysicalTotal     uintptr
	PhysicalAvailable uintptr
	SystemCache       uintptr
	KernelTotal       uintptr
	KernelPaged       uintptr
	KernelNonpaged    uintptr
	PageSize          uintptr
	HandleCount       uint32
	ProcessCount      uint32
	ThreadCount       uint32
}

// ReadMem reads system memory. Exported so the watchdog can use it without a
// full process sample.
func ReadMem() (SysMem, error) {
	var pi performanceInformation
	pi.Cb = uint32(unsafe.Sizeof(pi))
	r, _, err := procK32GetPerformanceInfo.Call(uintptr(unsafe.Pointer(&pi)), uintptr(pi.Cb))
	if r == 0 {
		return SysMem{}, err
	}
	ps := uint64(pi.PageSize)
	return SysMem{
		Total:       uint64(pi.PhysicalTotal) * ps,
		Avail:       uint64(pi.PhysicalAvailable) * ps,
		CommitUsed:  uint64(pi.CommitTotal) * ps,
		CommitLimit: uint64(pi.CommitLimit) * ps,
		Kernel:      uint64(pi.KernelPaged+pi.KernelNonpaged) * ps,
		KernelFixed: uint64(pi.KernelNonpaged) * ps,
	}, nil
}

// Uptime is how long the system has been running since it last really
// started. On Windows a shutdown with fast startup does not count as a
// start, which is the right reading here: what the system itself holds on
// to is only given back by a restart.
func Uptime() time.Duration { return windows.DurationSinceBoot() }

// filetimeEpochDiff is the number of 100 ns intervals between 1601 and 1970.
const filetimeEpochDiff = 116444736000000000

type detail struct {
	name, path, cmd string
	gen             uint64
}

type winSampler struct {
	buf   []byte
	cache map[ProcID]*detail
	gen   uint64
	lastN int
}

// New returns the platform sampler.
func New() Sampler {
	return &winSampler{buf: make([]byte, 1<<20), cache: make(map[ProcID]*detail, 512)}
}

func (s *winSampler) Track([]ProcID) {}

// Memory implements Sampler.
func (s *winSampler) Memory() (SysMem, error) { return ReadMem() }

// Clock is the wall clock: Windows stamps a new process with the system time,
// the same stepped value time.Now reads, so no allowance is needed.
func (s *winSampler) Clock() (now, step int64) { return time.Now().UnixNano(), 0 }

func (s *winSampler) query() error {
	for i := 0; i < 6; i++ {
		var retLen uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation,
			unsafe.Pointer(&s.buf[0]), uint32(len(s.buf)), &retLen)
		if err == nil {
			return nil
		}
		st, ok := err.(windows.NTStatus)
		if ok && (st == windows.STATUS_INFO_LENGTH_MISMATCH || st == windows.STATUS_BUFFER_TOO_SMALL) {
			n := len(s.buf) * 2
			if int(retLen)+(256<<10) > n {
				n = int(retLen) + (256 << 10)
			}
			s.buf = make([]byte, n)
			continue
		}
		return err
	}
	return errors.New("process table kept growing")
}

// Sample reads the process table with one system call. Path and command line
// are read once per new process and cached by (pid, create time).
func (s *winSampler) Sample() (*Snapshot, error) {
	now := time.Now()
	if err := s.query(); err != nil {
		return nil, err
	}
	mem, err := ReadMem()
	if err != nil {
		return nil, err
	}
	s.gen++
	out := make([]Proc, 0, s.lastN+32)
	off := uintptr(0)
	for {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&s.buf[off]))
		pid := uint32(p.UniqueProcessID)
		if pid != 0 { // pid 0 is the idle process: its CPU time is idle time
			create := (p.CreateTime - filetimeEpochDiff) * 100
			id := ProcID{PID: pid, Create: create}
			d := s.cache[id]
			if d == nil {
				d = &detail{name: p.ImageName.String()}
				if pid > 4 {
					d.path, d.cmd = queryDetails(pid, p.CreateTime)
				}
				s.cache[id] = d
			}
			d.gen = s.gen
			ws := p.WorkingSetPrivateSize
			if ws < 0 {
				ws = 0
			}
			out = append(out, Proc{
				PID:     pid,
				PPID:    uint32(p.InheritedFromUniqueProcessID),
				Create:  create,
				Name:    d.name,
				Path:    d.path,
				Cmdline: d.cmd,
				Mem:     uint64(ws),
				CPU:     time.Duration(p.UserTime+p.KernelTime) * 100,
				Threads: p.NumberOfThreads,
			})
		}
		if p.NextEntryOffset == 0 {
			break
		}
		off += uintptr(p.NextEntryOffset)
	}
	runtime.KeepAlive(s.buf)
	if len(s.cache) > len(out) {
		for id, d := range s.cache {
			if d.gen != s.gen {
				delete(s.cache, id)
			}
		}
	}
	s.lastN = len(out)
	return &Snapshot{At: now, Clock: now.UnixNano(), Procs: out, Mem: mem}, nil
}

func queryDetails(pid uint32, createFT int64) (path, cmd string) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(h)
	// Guard against the pid having been reused between the table read and now.
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) == nil {
		if int64(c.HighDateTime)<<32|int64(c.LowDateTime) != createFT {
			return "", ""
		}
	}
	var pbuf [1024]uint16
	n := uint32(len(pbuf))
	if windows.QueryFullProcessImageName(h, 0, &pbuf[0], &n) == nil {
		path = windows.UTF16ToString(pbuf[:n])
	}
	return path, queryCmdline(h)
}

func queryCmdline(h windows.Handle) string {
	buf := make([]byte, 2048)
	for i := 0; i < 3; i++ {
		var ret uint32
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation,
			unsafe.Pointer(&buf[0]), uint32(len(buf)), &ret)
		if err == nil {
			us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
			s := us.String()
			runtime.KeepAlive(buf)
			return s
		}
		if ret > uint32(len(buf)) {
			buf = make([]byte, ret+16)
			continue
		}
		return ""
	}
	return ""
}

// processBasicInformation mirrors PROCESS_BASIC_INFORMATION with integer fields
// only, so an address in another process is never stored in a Go pointer.
type processBasicInformation struct {
	ExitStatus                   uintptr
	PebBaseAddress               uintptr
	AffinityMask                 uintptr
	BasePriority                 uintptr
	UniqueProcessID              uintptr
	InheritedFromUniqueProcessID uintptr
}

func readRemote(h windows.Handle, addr uintptr, buf []byte) error {
	var n uintptr
	if err := windows.ReadProcessMemory(h, addr, &buf[0], uintptr(len(buf)), &n); err != nil {
		return err
	}
	if n != uintptr(len(buf)) {
		return errors.New("short read")
	}
	return nil
}

// Cwd reads the working directory out of the target's process parameters.
// It works for 64-bit processes of the same user and fails quietly otherwise.
func (s *winSampler) Cwd(pid uint32) (string, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return "", ErrUnsupported
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var pbi processBasicInformation
	var ret uint32
	if err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation,
		unsafe.Pointer(&pbi), uint32(unsafe.Sizeof(pbi)), &ret); err != nil {
		return "", err
	}
	if pbi.PebBaseAddress == 0 {
		return "", errors.New("no PEB")
	}
	var ptr [8]byte
	if err := readRemote(h, pbi.PebBaseAddress+unsafe.Offsetof(windows.PEB{}.ProcessParameters), ptr[:]); err != nil {
		return "", err
	}
	params := uintptr(binary.LittleEndian.Uint64(ptr[:]))
	if params == 0 {
		return "", errors.New("no process parameters")
	}
	// CurrentDirectory.DosPath is a UNICODE_STRING: u16 length, u16 max, pad, pointer.
	var us [16]byte
	if err := readRemote(h, params+unsafe.Offsetof(windows.RTL_USER_PROCESS_PARAMETERS{}.CurrentDirectory), us[:]); err != nil {
		return "", err
	}
	length := int(binary.LittleEndian.Uint16(us[0:2]))
	bufAddr := uintptr(binary.LittleEndian.Uint64(us[8:16]))
	if length == 0 || length > 4096 || bufAddr == 0 {
		return "", errors.New("empty cwd")
	}
	raw := make([]byte, length)
	if err := readRemote(h, bufAddr, raw); err != nil {
		return "", err
	}
	u16 := make([]uint16, length/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	dir := windows.UTF16ToString(u16)
	if len(dir) > 3 {
		dir = strings.TrimRight(dir, `\`)
	}
	return dir, nil
}
