package lite

import (
	"fmt"
	"testing"
)

func TestJournalPagesAcrossRingWrapAndResize(t *testing.T) {
	engine := &Engine{}
	engine.resizeJournal(512)
	for i := 0; i < 2222; i++ {
		engine.requests.Add(1)
		engine.addTrace(Trace{Name: fmt.Sprint(i), Type: 1, Assigned: "primary", Used: "backup", Success: i%2 == 0})
	}
	page := journalPage{Page: 1, PageSize: 50}
	engine.journal(&page, "backup", "A", true)
	if page.Requests != 2222 || page.Stored != 512 || page.Matched != 256 || len(page.Traces) != 50 ||
		page.Traces[0].Name != "2023" || page.Traces[49].Name != "2121" {
		t.Fatalf("unexpected page: requests=%d stored=%d matches=%d rows=%d", page.Requests, page.Stored, page.Matched, len(page.Traces))
	}
	engine.resizeJournal(128)
	if rows := engine.Traces(""); len(rows) != 128 || rows[0].Name != "2094" || rows[127].Name != "2221" {
		t.Fatal("resize did not preserve the newest events")
	}
}
