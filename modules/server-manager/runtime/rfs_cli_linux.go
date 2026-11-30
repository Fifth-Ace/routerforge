package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

// Use the owner's local socket rather than creating a second writer or asking
// the browser to send credentials over plaintext HTTP. Terminal echo is restored
// on success, error and the usual termination signals.
func readLocalToken() (string, error) {
	st, e := os.Stdin.Stat()
	if e != nil {
		return "", errCredential
	}
	if st.Mode()&os.ModeCharDevice != 0 {
		path, e := exec.LookPath("stty")
		if e != nil {
			return "", errors.New("stty unavailable; use private stdin pipe")
		}
		cmd := exec.Command(path, "-g")
		cmd.Stdin = os.Stdin
		raw, e := cmd.Output()
		if e != nil {
			return "", errCredential
		}
		state := strings.TrimSpace(string(raw))
		cmd = exec.Command(path, "-echo")
		cmd.Stdin = os.Stdin
		if cmd.Run() != nil {
			return "", errCredential
		}
		restore := func() { cmd := exec.Command(path, state); cmd.Stdin = os.Stdin; _ = cmd.Run(); fmt.Fprintln(os.Stderr) }
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer signal.Stop(sig)
		done := make(chan struct{})
		defer close(done)
		defer restore()
		go func() {
			select {
			case <-sig:
				restore()
				os.Exit(130)
			case <-done:
			}
		}()
		fmt.Fprint(os.Stderr, "RFS token (hidden): ")
		token, e := readTokenLine(os.Stdin)
		return token, e
	}
	return readTokenLine(os.Stdin)
}
func readTokenLine(r io.Reader) (string, error) {
	line, e := bufio.NewReader(io.LimitReader(r, 45)).ReadString('\n')
	if e != nil && e != io.EOF {
		return "", errCredential
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if !rfsToken.MatchString(line) {
		return "", errCredential
	}
	return line, nil
}
func localCredential(socket, catalog, id, remove string) error {
	if os.Geteuid() != 0 {
		return errors.New("root required")
	}
	action := "save"
	if remove != "" {
		id = remove
		action = "remove"
	}
	if !rfsID.MatchString(id) {
		return errCredential
	}
	st, e := os.Lstat(socket)
	if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600 {
		return errors.New("Server Module socket unavailable")
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return errCredential
	}
	s, e := contract.NewStore(catalog).Get()
	if e != nil {
		return errors.New("catalogue unavailable")
	}
	b, ok := connectionBinding(s, id)
	if !ok && action == "save" {
		return errors.New("RFS HTTPS connection required")
	}
	if ok {
		fmt.Fprintf(os.Stderr, "RFS target: %s:%d / %s\n", b.Host, b.Port, id)
	} else {
		fmt.Fprintln(os.Stderr, "RFS local binding:", id)
	}
	token := ""
	if action == "save" {
		token, e = readLocalToken()
		if e != nil {
			return e
		}
	}
	body, e := json.Marshal(map[string]string{"connectionId": id, "etag": s.Current.ETag, "confirm": id, "action": action, "token": token})
	if e != nil {
		return errCredential
	}
	tr := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequest(http.MethodPost, "http://unix/v1/rfs-credential", bytes.NewReader(body))
	if e != nil {
		return errCredential
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
	resp, e := client.Do(req)
	if e != nil {
		return errors.New("local credential request failed")
	}
	defer resp.Body.Close()
	var result struct {
		OK bool `json:"ok"`
	}
	if resp.StatusCode != 200 || strictJSON(io.LimitReader(resp.Body, 1024), &result) != nil || !result.OK {
		return fmt.Errorf("credential change rejected (HTTP %d)", resp.StatusCode)
	}
	fmt.Println("RFS_CREDENTIAL: PASS")
	return nil
}
