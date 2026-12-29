package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	wish "charm.land/wish/v2"
	"charm.land/wish/v2/activeterm"
	wishbt "charm.land/wish/v2/bubbletea"
	"github.com/charmbracelet/keygen"

	"github.com/forria64/plata/internal/config"
	"github.com/forria64/plata/internal/query"
	"github.com/forria64/plata/internal/tui"
)

type tuiSSHService struct {
	server *ssh.Server
	logger *slog.Logger
}

func newTUISSHService(
	boot *bootstrapped, service *query.Service, logger *slog.Logger,
) (*tuiSSHService, error) {
	cfg := boot.cfg
	keyPath, err := resolveHostKeyPath(boot.paths.DataDir, cfg.TUI.SSHHostKeyPath)
	if err != nil {
		return nil, err
	}
	hostKeyPEM, err := loadOrCreateHostKey(keyPath)
	if err != nil {
		return nil, err
	}
	opts := buildTUIOptions(cfg)
	handler := func(session ssh.Session) (tea.Model, []tea.ProgramOption) {
		sessionOpts := opts
		sessionOpts.Context = session.Context()
		if sessionPlainMode(session) {
			sessionOpts.IsPlain = true
		}
		return tui.NewModel(service, sessionOpts), []tea.ProgramOption{
			tea.WithContext(session.Context()),
		}
	}
	server, err := wish.NewServer(
		wish.WithAddress(cfg.TUI.SSHListen),
		wish.WithHostKeyPEM(hostKeyPEM),
		wish.WithMiddleware(
			wishbt.Middleware(handler),
			activeterm.Middleware(),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("creating SSH TUI server: %w", err)
	}
	return &tuiSSHService{server: server, logger: logger}, nil
}

func (s *tuiSSHService) logWarn(message string, args ...any) {
	if s.logger != nil {
		s.logger.Warn(message, args...)
	}
}

func (s *tuiSSHService) run(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.server.Addr)
	if err != nil {
		return fmt.Errorf("binding SSH TUI %s: %w", s.server.Addr, err)
	}
	if err := validateLoopbackListener(listener); err != nil {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			s.logWarn("SSH TUI listener close", "error", closeErr)
		}
		return err
	}
	defer func() {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			s.logWarn("SSH TUI listener close", "error", closeErr)
		}
	}()
	errCh := make(chan error, 1)
	go func() {
		errCh <- s.server.Serve(listener)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.server.Shutdown(shutdownCtx); err != nil &&
			!errors.Is(err, net.ErrClosed) && !errors.Is(err, ssh.ErrServerClosed) {
			s.logWarn("SSH TUI server shutdown", "error", err)
		}
		if err := s.server.Close(); err != nil &&
			!errors.Is(err, net.ErrClosed) && !errors.Is(err, ssh.ErrServerClosed) {
			s.logWarn("SSH TUI server close", "error", err)
		}
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			s.logWarn("SSH TUI listener close", "error", err)
		}
		err := <-errCh
		if err != nil && !errors.Is(err, ssh.ErrServerClosed) {
			return fmt.Errorf("SSH TUI shutdown: %w", err)
		}
		return nil
	case err := <-errCh:
		if err != nil && !errors.Is(err, ssh.ErrServerClosed) {
			return fmt.Errorf("SSH TUI server: %w", err)
		}
		return nil
	}
}

func sessionPlainMode(session ssh.Session) bool {
	if pty, _, ok := session.Pty(); ok && pty.Term == "dumb" {
		return true
	}
	return plainModeFromEnviron(session.Environ())
}

func plainModeFromEnviron(environ []string) bool {
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if key == "NO_COLOR" && value != "" {
			return true
		}
		if key == "TERM" && value == "dumb" {
			return true
		}
	}
	return false
}

func validateLoopbackListener(listener net.Listener) error {
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !tcpAddr.IP.IsLoopback() {
		return fmt.Errorf("SSH TUI listener %s is not loopback", listener.Addr())
	}
	return nil
}

func resolveHostKeyPath(dataDir, configured string) (string, error) {
	cleaned, err := config.HostKeyPath(configured)
	if err != nil {
		return "", fmt.Errorf("tui.%w", err)
	}
	if cleaned == "" {
		return filepath.Join(dataDir, "ssh_host_ed25519"), nil
	}
	return cleaned, nil
}

func loadOrCreateHostKey(path string) ([]byte, error) {
	parent := filepath.Dir(path)
	parentInfo, err := os.Lstat(parent)
	if err != nil {
		return nil, fmt.Errorf("checking host key directory %s: %w", parent, err)
	}
	if parentInfo.Mode()&os.ModeSymlink != 0 || !parentInfo.IsDir() {
		return nil, fmt.Errorf("host key directory %s must be a real directory", parent)
	}
	if stat, ok := parentInfo.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Geteuid() {
		return nil, fmt.Errorf("host key directory %s must be owned by the current user", parent)
	}
	if parentInfo.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("host key directory %s must not be group or world writable", parent)
	}
	keyPEM, exists, err := readHostKey(path)
	if err != nil {
		return nil, err
	}
	if exists {
		return keyPEM, nil
	}
	keyPair, err := keygen.New(path, keygen.WithKeyType(keygen.Ed25519))
	if err != nil {
		return nil, fmt.Errorf("generating host key: %w", err)
	}
	keyPEM = keyPair.RawProtectedPrivateKey()
	if len(keyPEM) == 0 {
		return nil, errors.New("host key has no private key data")
	}
	if err := writeHostKeyFileExclusive(path, keyPEM, 0o600); err != nil {
		return nil, err
	}
	publicKey := strings.TrimSpace(keyPair.AuthorizedKey()) + "\n"
	if err := writeHostKeyFile(path+".pub", []byte(publicKey), 0o644); err != nil {
		return nil, err
	}
	return keyPEM, nil
}

func readHostKey(path string) ([]byte, bool, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, false, nil
		}
		if errors.Is(err, syscall.ELOOP) {
			return nil, true, fmt.Errorf("host key path %s must not be a symlink", path)
		}
		return nil, false, fmt.Errorf("opening host key %s: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, true, fmt.Errorf("checking host key %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, true, fmt.Errorf("host key path %s must be a regular file", path)
	}
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, true, fmt.Errorf("host key %s must not carry special mode bits", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, true, fmt.Errorf("host key %s must be owner-only, got %o", path, info.Mode().Perm())
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Geteuid() {
		return nil, true, fmt.Errorf("host key %s must be owned by the current user", path)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, true, fmt.Errorf("reading host key %s: %w", path, err)
	}
	if len(data) == 0 {
		return nil, true, errors.New("host key file is empty")
	}
	return data, true, nil
}

func writeHostKeyTemp(path string, data []byte, mode os.FileMode) (string, error) {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".ssh-host-key-*")
	if err != nil {
		return "", fmt.Errorf("creating temporary host key: %w", err)
	}
	tempName := temp.Name()
	cleanup := func() { _ = temp.Close(); _ = os.Remove(tempName) }
	if err := temp.Chmod(mode); err != nil {
		cleanup()
		return "", fmt.Errorf("setting host key permissions: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return "", fmt.Errorf("writing host key: %w", err)
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return "", fmt.Errorf("syncing host key: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return "", fmt.Errorf("closing host key: %w", err)
	}
	return tempName, nil
}

func writeHostKeyFile(path string, data []byte, mode os.FileMode) error {
	tempName, err := writeHostKeyTemp(path, data, mode)
	if err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		_ = os.Remove(tempName)
		return fmt.Errorf("installing host key: %w", err)
	}
	return nil
}

func writeHostKeyFileExclusive(path string, data []byte, mode os.FileMode) error {
	tempName, err := writeHostKeyTemp(path, data, mode)
	if err != nil {
		return err
	}
	if err := os.Link(tempName, path); err != nil {
		_ = os.Remove(tempName)
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("host key %s already exists", path)
		}
		return fmt.Errorf("installing host key: %w", err)
	}
	_ = os.Remove(tempName)
	return nil
}
