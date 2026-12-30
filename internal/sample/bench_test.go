package sample

import "testing"

// How long one reading of the machine's real process table takes. Run with:
// go test -run xxx -bench . -benchmem ./internal/sample/
func BenchmarkSampleRealTable(b *testing.B) {
	s := New()
	if _, err := s.Sample(); err != nil {
		b.Skip(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	n := 0
	for i := 0; i < b.N; i++ {
		snap, err := s.Sample()
		if err != nil {
			b.Fatal(err)
		}
		n = len(snap.Procs)
	}
	b.ReportMetric(float64(n), "procs")
}
