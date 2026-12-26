package lite

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/miekg/dns"
)

const (
	defaultJournalDepth = 128
	maxJournalDepth     = 1024
	journalPageSize     = 50
)

type journalSettings struct {
	Depth int `json:"depth"`
}

func (m *Manager) loadJournalDepth() int {
	var settings journalSettings
	if err := readState(m.Path+".journal.json", &settings, 1024); err != nil {
		return defaultJournalDepth
	}
	return journalDepth(settings.Depth)
}

func journalDepth(value int) int {
	if value < defaultJournalDepth || value > maxJournalDepth {
		return defaultJournalDepth
	}
	return value
}

func (e *Engine) resizeJournal(depth int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	keep := min(depth, len(e.traces))
	rows := make([]Trace, keep, depth)
	for i := range rows {
		rows[i] = e.traces[(e.traceNext+len(e.traces)-keep+i)%len(e.traces)]
	}
	e.traces, e.traceNext, e.traceDepth = rows, 0, depth
}

type journalPage struct {
	Traces   []Trace `json:"traces"`
	Requests uint64  `json:"requests"`
	Stored   int     `json:"stored"`
	Matched  int     `json:"matched"`
	Depth    int     `json:"depth"`
	Page     int     `json:"page"`
	PageSize int     `json:"page_size"`
}

func (e *Engine) journal(page *journalPage, filter, kind string, errorsOnly bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	page.Requests = e.requests.Load()
	page.Stored = len(e.traces)
	page.Depth = journalDepth(e.traceDepth)
	filter = strings.ToLower(strings.TrimSpace(filter))
	for i := len(e.traces) - 1; i >= 0; i-- {
		row := e.traces[(e.traceNext+i)%len(e.traces)]
		if (errorsOnly && row.Success) || (kind != "" && dns.TypeToString[row.Type] != kind) {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(strings.Join([]string{
			row.Name, row.Client, row.DeviceName, row.DeviceMAC, row.Assigned, row.Used,
			row.AssignedEndpoint, row.UsedEndpoint,
		}, "\n")), filter) {
			continue
		}
		if page.Matched/page.PageSize == page.Page {
			page.Traces = append(page.Traces, row)
		}
		page.Matched++
	}
	// Legacy views display chronological data newest first by reversing it.
	for i, j := 0, len(page.Traces)-1; i < j; i, j = i+1, j-1 {
		page.Traces[i], page.Traces[j] = page.Traces[j], page.Traces[i]
	}
}

func (m *Manager) serveJournal(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		query := r.URL.Query()
		offset, _ := strconv.Atoi(query.Get("page"))
		page := journalPage{Traces: []Trace{}, Page: min(max(offset, 0), maxJournalDepth/journalPageSize), PageSize: journalPageSize}
		m.mu.Lock()
		engine := m.engine
		page.Depth = journalDepth(m.journalDepth)
		m.mu.Unlock()
		if engine != nil {
			engine.journal(&page, query.Get("filter"), query.Get("type"), query.Get("errors") == "1")
		}
		jsonResponse(w, http.StatusOK, page)
	case http.MethodPost:
		var body journalSettings
		if err := mutation(r, &body); err != nil || journalDepth(body.Depth) != body.Depth {
			jsonResponse(w, http.StatusBadRequest, map[string]string{"error": "invalid DNS journal depth"})
			return
		}
		m.operations.Lock()
		defer m.operations.Unlock()
		if err := m.loadIntent(); err != nil {
			jsonResponse(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		data, _ := json.Marshal(body)
		if err := atomicFile(m.Path+".journal.json", data); err != nil {
			jsonResponse(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		m.mu.Lock()
		m.journalDepth = body.Depth
		if m.engine != nil {
			m.engine.resizeJournal(body.Depth)
		}
		m.mu.Unlock()
		jsonResponse(w, http.StatusOK, map[string]int{"depth": body.Depth})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
