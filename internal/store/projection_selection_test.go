package store

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/frontier-ai-next/Um-mem/memory"
)

// Synthetic read fixture only. Every payload has its own record ID and an
// outbox entry. Timing excludes fixture creation and includes record decoding.
func projectionFixture(t testing.TB, n int) *Index {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.sqlite")
	if err := CreateIndex(path); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../memory/testdata/record_bound_v9.json")
	if err != nil {
		t.Fatal(err)
	}
	writer, err := OpenWriter(path, "alpha", "team", "hindsight")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
	}()
	record, err := memory.DecodeCanonicalRecord(fixture)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := writer.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`INSERT INTO blocks VALUES (?,'alpha','','','','workspace','candidate','durable','on_demand','warm',
 'advisory','agent_reported','unverified','not_requested','',?,'','')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stmt.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("mem_%d", i)
		m := *record.BlockMembership
		m.RecordID = id
		data := strings.NewReplacer(record.BlockID, id, m.MembershipRevisionID, m.RevisionHash()).Replace(string(fixture))
		if _, err := stmt.Exec(id, data); err != nil {
			t.Fatal(err)
		}
	}
	err = tx.Commit()
	if err != nil {
		t.Fatal(err)
	}
	_, err = writer.db.Exec(`INSERT INTO memory_temporal_index SELECT workspace_id,block_id,block_id,block_id,'','','',1 FROM blocks;
 INSERT INTO write_outbox SELECT NULL,block_id,workspace_id,'hindsight','','','committed','','','' FROM blocks;`)
	if err != nil {
		t.Fatal(err)
	}
	index, err := OpenIndex(path, "alpha", "team")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := index.Close(); err != nil {
			t.Error(err)
		}
	})
	return index
}

func TestProjectionSelectionMatchesFullScan(t *testing.T) {
	index := projectionFixture(t, 12)
	all, err := index.ProjectionRows(t.Context())
	if err != nil || len(all) != 12 {
		t.Fatalf("fixture %d: %v", len(all), err)
	}
	got, err := index.ProjectionRowsForIDs(t.Context(), []string{"mem_2", "mem_1", "mem_2", "missing"})
	if err != nil || !reflect.DeepEqual(got, []ProjectionRow{all[0], all[4]}) {
		t.Fatalf("different selection %d, %v", len(got), err)
	}
	empty, err := index.ProjectionRowsForIDs(t.Context(), nil)
	if err != nil || len(empty) != 0 {
		t.Fatal("empty selection widened")
	}
}

func BenchmarkProjectionSelection(b *testing.B) {
	for _, n := range []int{1000, 10000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			index := projectionFixture(b, n)
			for _, mode := range []string{"focus", "scan"} {
				b.Run(mode, func(b *testing.B) {
					ids := []string{"mem_2", "mem_1"}
					b.ReportAllocs()
					for b.Loop() {
						var rows []ProjectionRow
						var err error
						if mode == "scan" {
							rows, err = index.ProjectionRows(b.Context())
						} else {
							rows, err = index.ProjectionRowsForIDs(b.Context(), ids)
						}
						if err != nil || len(rows) < 2 {
							b.Fatal(len(rows), err)
						}
					}
				})
			}
		})
	}
}
