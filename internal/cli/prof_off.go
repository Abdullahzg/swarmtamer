//go:build !prof

package cli

// startProfile does nothing in a normal build; see prof_on.go.
func startProfile() func() { return func() {} }
