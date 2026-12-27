package dnsrouter

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

type UpstreamProbeResult struct {
	ID         string `json:"id"`
	Query      string `json:"query"`
	Transport  string `json:"transport"`
	Measured   bool   `json:"measured"`
	LatencyMS  int64  `json:"latency_ms,omitempty"`
	Response   string `json:"response,omitempty"`
	Error      string `json:"error,omitempty"`
	MeasuredAt string `json:"measured_at,omitempty"`
}

func buildProbeQuery(name string, qtype uint16) ([]byte, error) {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if name == "" || len(name) > 253 || strings.Contains(name, "..") {
		return nil, errors.New("invalid probe name")
	}
	labels := strings.Split(name, ".")
	query := make([]byte, 12, len(name)+18)
	// A fresh, deterministic transaction ID is sufficient for a one-shot probe;
	// the response is still validated against the question by exchange().
	query[0], query[1] = 0x52, 0x46
	query[2], query[5] = 1, 1
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return nil, errors.New("invalid probe label")
		}
		query = append(query, byte(len(label)))
		query = append(query, label...)
	}
	query = append(query, 0)
	var tail [4]byte
	binary.BigEndian.PutUint16(tail[:2], qtype)
	binary.BigEndian.PutUint16(tail[2:], 1)
	query = append(query, tail[:]...)
	return query, nil
}

func probeUpstream(ctx context.Context, f *ShadowForwarder, upstream Upstream, name string, qtype uint16) UpstreamProbeResult {
	r := UpstreamProbeResult{ID: upstream.ID, Query: name, Transport: upstream.Transport, MeasuredAt: time.Now().UTC().Format(time.RFC3339)}
	query, err := buildProbeQuery(name, qtype)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	started := time.Now()
	response, err := f.exchange(ctx, upstream, query)
	r.LatencyMS = time.Since(started).Milliseconds()
	r.Measured = true
	if err != nil {
		r.Error = err.Error()
		return r
	}
	if !sameDNSQuestion(query, response) {
		r.Error = "invalid DNS response"
		return r
	}
	r.Response = "valid"
	return r
}

func (r UpstreamProbeResult) validate() error {
	if r.ID == "" {
		return fmt.Errorf("upstream id is required")
	}
	return nil
}
