package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The main binary starts once for every hook call, so what it links in is
// paid for many times a minute. Go's crypto packages carry a 32 MB static
// buffer (crypto/internal/fips140/drbg.memory) that Windows charges to every
// process the moment it starts, and net/http pulls crypto in. Found in the
// first integration run: eight waiting hooks used up a 640 MB test cage on
// their own. Neither package may come back.
func TestBinaryLinksNoCryptoOrHTTP(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		goTool = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	out, err := exec.Command(goTool, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	n := 0
	for _, pkg := range strings.Fields(string(out)) {
		n++
		if pkg == "net/http" || pkg == "crypto" || strings.HasPrefix(pkg, "crypto/") || strings.HasPrefix(pkg, "net/http/") {
			t.Errorf("the main binary links %s", pkg)
		}
	}
	if n < 20 {
		t.Fatalf("go list reported only %d packages: %s", n, out)
	}
}
