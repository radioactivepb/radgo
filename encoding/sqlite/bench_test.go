package sqlite

import (
	"os"
	"testing"
)

// BenchmarkScan scans the table t of the database named by SQLITE_BENCH.
func BenchmarkScan(b *testing.B) {
	path := os.Getenv("SQLITE_BENCH")
	if path == "" {
		b.Skip("set SQLITE_BENCH to a database with a table t")
	}
	db, err := OpenFile(path, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	t, _ := db.Table("t")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n := 0
		if err := t.Scan(func(Row) bool { n++; return true }); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(n), "rows")
	}
}
