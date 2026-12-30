package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

// Socket is owner-only from creation. Never unlink a pre-existing path; a stale
// socket needs deliberate recovery rather than risking another running daemon.
func listen(socket string) (*net.UnixListener, error) {
	if _, err := os.Lstat(socket); err == nil {
		return nil, errors.New("socket path already exists")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	old := syscall.Umask(0077)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(socket, 0600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}
func run(socket, catalog, uiPath string) error {
	l, err := listen(socket)
	if err != nil {
		return err
	}
	defer l.Close()
	store := contract.NewStore(catalog)
	m := newMonitor()
	mux := http.NewServeMux()
	registerServerManagerUI(mux, uiPath)
	mux.Handle("/", handler(store, m))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go m.loop(ctx, store)
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = srv.Shutdown(c)
		case <-done:
		}
	}()
	err = srv.Serve(l)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func main() {
	socket := flag.String("socket", "/opt/var/run/routerforge-server-manager.sock", "Unix socket")
	catalogue := flag.String("catalog", "/opt/etc/routerforge/policy-catalog-v1.json", "existing Core catalogue")
	uiPath := flag.String("ui", "/opt/share/routerforge/modules/server-manager/ui", "module UI directory")
	bindID := flag.String("rfs-bind", "", "bind RFS token from stdin through local socket")
	removeID := flag.String("rfs-remove", "", "remove locally bound RFS token")
	hostID := flag.String("ssh-host-trust", "", "inspect or manage the SSH host key for a catalogue connection")
	hostAction := flag.String("ssh-host-action", "", "status, probe, trust or forget")
	hostFingerprint := flag.String("ssh-host-fingerprint", "", "independently verified or previously stored SHA256 fingerprint")
	helperHost := flag.String("ssh-probe-helper-host", "", "internal isolated Ed25519 probe")
	helperPort := flag.Int("ssh-probe-helper-port", 0, "internal isolated probe port")
	sshAuthHelper := flag.Bool("ssh-auth-helper", false, "internal isolated authentication check")
	sshTerminalHelper := flag.Bool("ssh-terminal-helper", false, "internal isolated SSH terminal")
	sftpHelper := flag.Bool("sftp-helper", false, "internal isolated SFTP subsystem")
	proxyHelper := flag.Bool("proxy-helper", false, "internal isolated RFS proxy control")
	backupHelper := flag.Bool("backup-helper", false, "internal isolated RFS backup control")
	backupCredentialsHelper := flag.Bool("backup-credentials-helper", false, "internal isolated RFS backup credentials")
	doctorHelper := flag.Bool("doctor-helper", false, "internal isolated distributed diagnostic observer")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "RouterForge Server Manager")
		fmt.Fprintln(os.Stderr, "Usage: routerforge-server-manager [options]")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Daemon options: -socket PATH -catalog PATH")
		fmt.Fprintln(os.Stderr, "RFS credential: -rfs-bind CONNECTION_ID (token from stdin), -rfs-remove CONNECTION_ID")
		fmt.Fprintln(os.Stderr, "SSH trust: -ssh-host-trust ID [-ssh-host-action status|probe|trust|forget]")
		fmt.Fprintln(os.Stderr, "Internal helper flags are reserved for supervised module workers.")
		fmt.Fprintln(os.Stderr, "")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *backupHelper || *backupCredentialsHelper {
		mode := "backup"
		if *backupCredentialsHelper {
			mode = "backup-credentials"
		}
		if (*backupHelper && *backupCredentialsHelper) || *doctorHelper || *proxyHelper || *sftpHelper || *sshTerminalHelper || *sshAuthHelper || *helperHost != "" || *helperPort != 0 || *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localSFTPHelper(mode) != nil {
			os.Exit(1)
		}
		return
	}
	if *doctorHelper {
		if *proxyHelper || *sftpHelper || *sshTerminalHelper || *sshAuthHelper || *helperHost != "" || *helperPort != 0 || *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localDoctorHelper() != nil {
			os.Exit(1)
		}
		return
	}
	if *proxyHelper {
		if *sftpHelper || *sshTerminalHelper || *sshAuthHelper || *helperHost != "" || *helperPort != 0 || *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localSFTPHelper("proxy") != nil {
			os.Exit(1)
		}
		return
	}
	if *sftpHelper {
		if *sshTerminalHelper || *sshAuthHelper || *helperHost != "" || *helperPort != 0 || *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localSFTPHelper() != nil {
			os.Exit(1)
		}
		return
	}
	if *sshTerminalHelper {
		if *sshAuthHelper || *helperHost != "" || *helperPort != 0 || *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localSSHTerminalHelper() != nil {
			os.Exit(1)
		}
		return
	}
	if *sshAuthHelper {
		if *helperHost != "" || *helperPort != 0 || *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localSSHAuthHelper() != nil {
			os.Exit(1)
		}
		return
	}
	if *helperHost != "" || *helperPort != 0 {
		if *hostID != "" || *hostAction != "" || *hostFingerprint != "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 || localSSHProbeHelper(*helperHost, *helperPort) != nil {
			os.Exit(1)
		}
		return
	}
	if *hostID != "" || *hostAction != "" || *hostFingerprint != "" {
		if *hostID == "" || *bindID != "" || *removeID != "" || flag.NArg() != 0 {
			fmt.Fprintln(os.Stderr, "choose one SSH host trust action")
			os.Exit(2)
		}
		if *hostAction == "" {
			*hostAction = "status"
		}
		if err := localHostTrust(*socket, *catalogue, *hostID, *hostAction, *hostFingerprint); err != nil {
			fmt.Fprintln(os.Stderr, "server-manager:", err)
			os.Exit(1)
		}
		return
	}
	if *bindID != "" || *removeID != "" {
		if *bindID != "" && *removeID != "" {
			fmt.Fprintln(os.Stderr, "choose one credential action")
			os.Exit(2)
		}
		if err := localCredential(*socket, *catalogue, *bindID, *removeID); err != nil {
			fmt.Fprintln(os.Stderr, "server-manager:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*socket, *catalogue, *uiPath); err != nil {
		fmt.Fprintln(os.Stderr, "server-manager:", err)
		os.Exit(1)
	}
}
