package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

// Public fingerprints may be passed as arguments. A trust mutation still
// requires an independently checked exact fingerprint and an explicit action.
func localHostTrust(socket, catalog, id, action, fingerprint string) error {
	if os.Geteuid() != 0 || !rfsID.MatchString(id) {
		return errors.New("root and valid connection ID required")
	}
	st, e := os.Lstat(socket)
	if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600 {
		return errors.New("Server Module socket unavailable")
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return errors.New("Server Module socket owner invalid")
	}
	s, e := contract.NewStore(catalog).Get()
	if e != nil {
		return errors.New("catalogue unavailable")
	}
	body, e := json.Marshal(hostTrustRequest{ConnectionID: id, ETag: s.Current.ETag, Action: action, Confirm: id, Fingerprint: fingerprint})
	if e != nil {
		return e
	}
	tr := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequest(http.MethodPost, "http://unix/v1/ssh-host-trust", bytes.NewReader(body))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
	resp, e := client.Do(req)
	if e != nil {
		return errors.New("local SSH trust request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var problem struct {
			Error string `json:"error"`
		}
		if strictJSON(io.LimitReader(resp.Body, 1024), &problem) == nil {
			return fmt.Errorf("SSH trust rejected: %s", problem.Error)
		}
		return fmt.Errorf("SSH trust rejected (HTTP %d)", resp.StatusCode)
	}
	var result hostTrustResult
	if strictJSON(io.LimitReader(resp.Body, 4096), &result) != nil {
		return errors.New("invalid SSH trust response")
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

// Internal one-shot helper. No credentials, sessions, shell or file writes.
func localSSHProbeHelper(host string, port int) error {
	if os.Geteuid() != 0 || host == "" || len(host) > 253 || port < 1 || port > 65535 {
		return errHostKeyUntrusted
	}
	key, err := observeSSHHostKey(context.Background(), binding{Host: host, Port: port})
	if err != nil || !validHostKey(key) {
		return errHostKeyUntrusted
	}
	_, err = os.Stdout.Write(key.Marshal())
	return err
}
