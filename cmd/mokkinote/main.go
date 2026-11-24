package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hidxt/mokkinote/internal/ai"
	"github.com/hidxt/mokkinote/internal/attachments"
	"github.com/hidxt/mokkinote/internal/auth"
	"github.com/hidxt/mokkinote/internal/config"
	mrypto "github.com/hidxt/mokkinote/internal/crypto"
	"github.com/hidxt/mokkinote/internal/db"
	"github.com/hidxt/mokkinote/internal/httpapi"
	"github.com/hidxt/mokkinote/internal/migration"
	"github.com/hidxt/mokkinote/internal/mindmaps"
	"github.com/hidxt/mokkinote/internal/niannian"
	"github.com/hidxt/mokkinote/internal/notes"
	msync "github.com/hidxt/mokkinote/internal/sync"
)

func main() {
	if len(os.Args) < 2 {
		if err := runServe(os.Args[1:]); err != nil {
			fatal(err)
		}
		return
	}

	switch os.Args[1] {
	case "serve":
		if err := runServe(os.Args[2:]); err != nil {
			fatal(err)
		}
	case "admin":
		if err := runAdmin(os.Args[2:]); err != nil {
			fatal(err)
		}
	case "keys":
		if err := runKeys(os.Args[2:]); err != nil {
			fatal(err)
		}
	case "version", "--version", "-v":
		fmt.Printf("mokkinote %s\n", config.AppVersion)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `MokkiNote (默栖) Server & Maintenance CLI

Usage:
  mokkinote serve [--addr 127.0.0.1:8080]
  mokkinote admin reset-2fa --username <user> [--db <path>] [--manifest <path>]
  mokkinote keys rekey-db [--db <path>] [--manifest <path>] [--preserve-recovery-key]
  mokkinote keys rewrap-kek --old-key-file <path> --new-key-file <path> [--manifest <path>]
  mokkinote keys recover --new-key-file <path> [--manifest <path>]
  mokkinote version`)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addrOverride := fs.String("addr", "", "HTTP listen address (overrides MOKKINOTE_ADDR)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if strings.TrimSpace(*addrOverride) != "" {
		cfg.Addr = strings.TrimSpace(*addrOverride)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	kekMaster, err := mrypto.LoadMasterKey(cfg.MasterKeyFile, cfg.MasterKeyEnv, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	defer clear(kekMaster[:])

	manifest, unlocked, pendingRecoveryKey, err := loadOrBootstrapKeys(cfg, kekMaster)
	if err != nil {
		return err
	}
	defer unlocked.Zero()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := db.Open(ctx, cfg.DBPath, unlocked.DEKDB)
	if err != nil {
		return fmt.Errorf("open sqlcipher database: %w", err)
	}
	defer store.Close()

	cipherVer, err := store.CipherVersion(ctx)
	if err != nil {
		return fmt.Errorf("query cipher_version: %w", err)
	}
	if err := store.Migrate(ctx); err != nil {
		return fmt.Errorf("apply database migrations: %w", err)
	}

	authSvc := auth.NewService(store, cfg, &unlocked, manifest.RecoveryKeyFingerprint, pendingRecoveryKey, auth.RealClock{})
	emittedToken, err := authSvc.EnsureBootstrapRow(ctx, cfg.SetupToken)
	if err != nil {
		return fmt.Errorf("ensure bootstrap row: %w", err)
	}
	if emittedToken != "" {
		fmt.Fprintf(os.Stderr, "\n[MokkiNote First-Run Setup Token (valid 30m, single-use)]\n%s\n\n", emittedToken)
	}

	syncSvc := msync.NewService(store, msync.NewHub(), auth.RealClock{})
	notesSvc := notes.NewService(store, authSvc, syncSvc, auth.RealClock{})
	attSvc, err := attachments.NewService(store, cfg, &unlocked, authSvc, syncSvc, auth.RealClock{})
	if err != nil {
		return fmt.Errorf("init attachment service: %w", err)
	}
	defer attSvc.WaitJobs()
	mmSvc := mindmaps.NewService(store, syncSvc, auth.RealClock{})

	// Initialize legacy migration service pointing directly at the attachments blobs root,
	// and execute startup crash-recovery before opening HTTP traffic.
	migSvc := migration.NewService(store, &unlocked, syncSvc.Hub(), cfg.DataDir, filepath.Join(cfg.DataDir, "attachments", "blobs"), nil)
	if err := migSvc.Recover(ctx); err != nil {
		return fmt.Errorf("recover interrupted migration jobs: %w", err)
	}
	defer migSvc.Wait()

	// Initialize v1.1.0 BYOK AI (strictly production SSRF netguard: allowLoopbackForTest=false) and Niannian workspace.
	aiSvc := ai.NewService(store, &unlocked, false)
	niannianSvc := niannian.NewService(store, aiSvc, attSvc, notesSvc, syncSvc.Hub(), nil)

	staticDir := strings.TrimSpace(os.Getenv("MOKKINOTE_STATIC_DIR"))
	if staticDir == "" {
		if info, err := os.Stat("./web/dist"); err == nil && info.IsDir() {
			staticDir = "./web/dist"
		}
	}

	apiServer := httpapi.NewServerWithServices(cfg, authSvc, httpapi.Services{
		Sync:        syncSvc,
		Notes:       notesSvc,
		Attachments: attSvc,
		Mindmaps:    mmSvc,
		Migration:   migSvc,
		AI:          aiSvc,
		Niannian:    niannianSvc,
		StaticDir:   staticDir,
	}, logger)
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           apiServer,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("mokkinote_server_starting",
			"addr", cfg.Addr,
			"version", config.AppVersion,
			"cipherVersion", cipherVer,
		)
		if serveErr := httpSrv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("mokkinote_server_shutting_down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	case serveErr := <-errCh:
		return serveErr
	}
}

func loadOrBootstrapKeys(cfg *config.Config, kekMaster [32]byte) (*mrypto.KeyManifest, mrypto.UnlockedKeys, string, error) {
	_, manifestErr := os.Stat(cfg.ManifestPath)
	_, dbErr := os.Stat(cfg.DBPath)
	manifestExists := manifestErr == nil
	dbExists := dbErr == nil

	// Fail-Closed (S3): refuse to bootstrap a brand-new key manifest if an encrypted DB already exists.
	if dbExists && !manifestExists {
		return nil, mrypto.UnlockedKeys{}, "", fmt.Errorf("database %s exists without key manifest %s; refusing to overwrite (S3 fail-closed)", cfg.DBPath, cfg.ManifestPath)
	}
	if manifestExists {
		m, keys, err := mrypto.OpenManifest(cfg.ManifestPath, kekMaster)
		if err != nil {
			return nil, mrypto.UnlockedKeys{}, "", fmt.Errorf("unlock key manifest: %w", err)
		}
		return m, keys, "", nil
	}
	m, keys, recoveryPlain, err := mrypto.BootstrapManifest(cfg.ManifestPath, kekMaster)
	if err != nil {
		return nil, mrypto.UnlockedKeys{}, "", fmt.Errorf("bootstrap key manifest: %w", err)
	}
	return m, keys, recoveryPlain, nil
}

func runAdmin(args []string) error {
	if len(args) < 1 || args[0] != "reset-2fa" {
		return errors.New("usage: mokkinote admin reset-2fa --username <user> [--db <path>] [--manifest <path>]")
	}
	fs := flag.NewFlagSet("admin reset-2fa", flag.ContinueOnError)
	username := fs.String("username", "", "target username")
	dbFlag := fs.String("db", "", "path to SQLCipher database")
	manifestFlag := fs.String("manifest", "", "path to key-manifest.json")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return errors.New("--username is required")
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	if *dbFlag != "" {
		cfg.DBPath = *dbFlag
	}
	if *manifestFlag != "" {
		cfg.ManifestPath = *manifestFlag
	}

	kekMaster, err := mrypto.LoadMasterKey(cfg.MasterKeyFile, cfg.MasterKeyEnv, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	defer clear(kekMaster[:])

	_, unlocked, err := mrypto.OpenManifest(cfg.ManifestPath, kekMaster)
	if err != nil {
		return fmt.Errorf("open key manifest: %w", err)
	}
	defer unlocked.Zero()

	ctx := context.Background()
	store, err := db.Open(ctx, cfg.DBPath, unlocked.DEKDB)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer store.Close()

	userID, err := auth.OfflineResetTwoFactor(ctx, store, *username)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "2FA reset complete for user=%q (id=%s): TOTP cleared, recovery codes deleted, rate limits cleared, all sessions & PATs revoked.\n", *username, userID)
	return nil
}

func runKeys(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: mokkinote keys <rekey-db|rewrap-kek|recover> [flags]")
	}
	switch args[0] {
	case "rekey-db":
		return runKeysRekeyDB(args[1:])
	case "rewrap-kek":
		return runKeysRewrapKEK(args[1:])
	case "recover":
		return runKeysRecover(args[1:])
	default:
		return fmt.Errorf("unknown keys subcommand %q", args[0])
	}
}

func runKeysRekeyDB(args []string) error {
	fs := flag.NewFlagSet("keys rekey-db", flag.ContinueOnError)
	dbFlag := fs.String("db", "", "path to SQLCipher database")
	manifestFlag := fs.String("manifest", "", "path to key-manifest.json")
	preserveRecovery := fs.Bool("preserve-recovery-key", false, "keep existing RecoveryKey (reads it from stdin)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	if *dbFlag != "" {
		cfg.DBPath = *dbFlag
	}
	if *manifestFlag != "" {
		cfg.ManifestPath = *manifestFlag
	}

	kekMaster, err := mrypto.LoadMasterKey(cfg.MasterKeyFile, cfg.MasterKeyEnv, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	defer clear(kekMaster[:])

	var oldRecovery string
	if *preserveRecovery {
		fmt.Fprint(os.Stderr, "Enter existing Recovery Key: ")
		oldRecovery, err = readLineTrimmed(os.Stdin)
		if err != nil {
			return fmt.Errorf("read recovery key from stdin: %w", err)
		}
	}

	manifest, newRecovery, err := db.RekeyDatabase(context.Background(), cfg.DBPath, cfg.ManifestPath, kekMaster, oldRecovery)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "SQLCipher database rekeyed successfully (keyId=%s, recoveryFingerprint=%s).\n", manifest.KeyID, manifest.RecoveryKeyFingerprint)
	if newRecovery != "" {
		fmt.Fprintf(os.Stderr, "\n[NEW Recovery Key — store offline immediately; old Recovery Key is now invalid]\n%s\n\n", newRecovery)
	}
	return nil
}

func runKeysRewrapKEK(args []string) error {
	fs := flag.NewFlagSet("keys rewrap-kek", flag.ContinueOnError)
	manifestFlag := fs.String("manifest", "", "path to key-manifest.json")
	oldKeyFile := fs.String("old-key-file", "", "path to current master key file")
	newKeyFile := fs.String("new-key-file", "", "path to new master key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *oldKeyFile == "" || *newKeyFile == "" {
		return errors.New("--old-key-file and --new-key-file are required")
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	if *manifestFlag != "" {
		cfg.ManifestPath = *manifestFlag
	}

	oldKek, err := mrypto.LoadMasterKey(*oldKeyFile, "", cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load old key: %w", err)
	}
	defer clear(oldKek[:])

	newKek, err := mrypto.LoadMasterKey(*newKeyFile, "", cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load new key: %w", err)
	}
	defer clear(newKek[:])

	m, err := mrypto.RewrapKEK(cfg.ManifestPath, oldKek, newKek)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "KEK re-wrap complete for manifest %s (keyId=%s).\n", cfg.ManifestPath, m.KeyID)
	return nil
}

func runKeysRecover(args []string) error {
	fs := flag.NewFlagSet("keys recover", flag.ContinueOnError)
	manifestFlag := fs.String("manifest", "", "path to key-manifest.json")
	newKeyFile := fs.String("new-key-file", "", "path to replacement master key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *newKeyFile == "" {
		return errors.New("--new-key-file is required")
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	if *manifestFlag != "" {
		cfg.ManifestPath = *manifestFlag
	}

	newKek, err := mrypto.LoadMasterKey(*newKeyFile, "", cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load new key: %w", err)
	}
	defer clear(newKek[:])

	fmt.Fprint(os.Stderr, "Enter Recovery Key: ")
	recoveryKey, err := readLineTrimmed(os.Stdin)
	if err != nil {
		return fmt.Errorf("read recovery key: %w", err)
	}

	m, unlocked, err := mrypto.RecoverManifest(cfg.ManifestPath, recoveryKey, newKek)
	if err != nil {
		return err
	}
	unlocked.Zero()
	fmt.Fprintf(os.Stderr, "Key manifest recovered under new master key (keyId=%s).\n", m.KeyID)
	return nil
}

func readLineTrimmed(r *os.File) (string, error) {
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return "", err
		}
		return "", errors.New("empty stdin")
	}
	return strings.TrimSpace(sc.Text()), nil
}
