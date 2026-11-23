package migration

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hidxt/mokkinote/internal/db"
)

var sqliteFiles = []struct{ kind, name, suffix string }{
	{FileDB, "source.db", ""}, {FileWAL, "source.db-wal", "-wal"}, {FileSHM, "source.db-shm", "-shm"},
}

type sourceHashes map[string]string

type snapshotInfo struct {
	SourcePath string
	AssetsDir  string
	Before     sourceHashes
	After      sourceHashes
	WalMode    bool
}

func (info snapshotInfo) sourceReport(kind, version string) SourceReport {
	hashes := map[string]any{"unchanged": info.After != nil}
	for _, f := range sqliteFiles {
		if sum := info.Before[f.kind]; sum != "" {
			hashes[f.kind+"Sha256Before"] = sum
		}
		if sum := info.After[f.kind]; sum != "" {
			hashes[f.kind+"Sha256After"] = sum
		}
		if info.Before[f.kind] != info.After[f.kind] {
			hashes["unchanged"] = false
		}
	}
	return SourceReport{DetectedProduct: kind, DetectedSchemaVersion: version, WalModeDetected: info.WalMode,
		WalFileProvided: info.Before[FileWAL] != "", SourceFilesVerifiedReadOnly: hashes["unchanged"] == true, SourceFileChecksums: hashes}
}

func shaBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func fileDigest(ctx context.Context, f *os.File) (string, error) {
	defer f.Close()
	h := sha256.New()
	_, err := io.Copy(h, contextReader{ctx, f})
	return hex.EncodeToString(h.Sum(nil)), err
}

func checkContained(root, child string) error {
	rel, err := filepath.Rel(root, child)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || !filepath.IsLocal(rel) {
		return ErrUnsafePath
	}
	return nil
}

// checkComponents rejects links and reparse points, including intermediate directories.
func checkComponents(root, child string) error {
	rel, err := filepath.Rel(root, child)
	if err != nil || (rel != "." && !filepath.IsLocal(rel)) {
		return ErrUnsafePath
	}
	for _, name := range strings.Split(rel, string(os.PathSeparator)) {
		root = filepath.Join(root, name)
		info, err := os.Lstat(root)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(info) {
			return ErrUnsafePath
		}
	}
	return nil
}

func checkedLocalPath(raw string, directory bool) (string, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if normalized == "" || strings.HasPrefix(normalized, "//") || strings.HasPrefix(strings.ToLower(normalized), "file:") || strings.ContainsRune(raw, 0) {
		return "", ErrUnsafePath
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", ErrUnsafePath
	}
	if strings.HasPrefix(filepath.ToSlash(abs), "//") || strings.Contains(strings.TrimPrefix(abs, filepath.VolumeName(abs)), ":") {
		return "", ErrUnsafePath
	}
	root := filepath.VolumeName(abs) + string(os.PathSeparator)
	if err := checkComponents(root, abs); err != nil {
		return "", err
	}
	resolved, err := resolvePath(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return "", ErrUnsafePath
	}
	return resolved, nil
}

func openPrivateDir(base, relative string) (*os.Root, error) {
	if err := os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	trusted, err := checkedLocalPath(base, true)
	if err != nil {
		return nil, stageError("validate data directory", err)
	}
	root, err := os.OpenRoot(trusted)
	if err != nil {
		return nil, stageError("open data directory", err)
	}
	defer root.Close()
	if err := root.MkdirAll(relative, 0700); err != nil {
		return nil, stageError("create work directory", err)
	}
	if err := checkComponents(trusted, filepath.Join(trusted, relative)); err != nil {
		return nil, stageError("validate work directory", err)
	}
	child, err := root.OpenRoot(relative)
	if err != nil {
		return nil, stageError("open work directory", err)
	}
	return child, nil
}

func readJSON(root *os.Root, name string, dst any) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(f).Decode(dst)
}

func writeJSON(root *os.Root, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp := name + ".partial"
	if err := root.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeNew(root, tmp, bytes.NewReader(data)); err != nil {
		return err
	}
	if err := safeRename(root, tmp, name); err != nil {
		return errors.Join(err, root.Remove(tmp))
	}
	return nil
}

// safeRename uses os.Root.Rename first, with a strictly containment-verified fallback
// for Windows AppContainer environments where NtSetInformationFile(RootDirectory) returns ERROR_INVALID_HANDLE.
func safeRename(root *os.Root, oldRel, newRel string) error {
	err := root.Rename(oldRel, newRel)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	oldAbs := filepath.Join(root.Name(), filepath.FromSlash(oldRel))
	newAbs := filepath.Join(root.Name(), filepath.FromSlash(newRel))
	if cErr := checkContained(root.Name(), oldAbs); cErr != nil {
		return err
	}
	if cErr := checkContained(root.Name(), newAbs); cErr != nil {
		return err
	}
	if cErr := checkComponents(root.Name(), filepath.Dir(oldAbs)); cErr != nil {
		return err
	}
	if cErr := checkComponents(root.Name(), filepath.Dir(newAbs)); cErr != nil {
		return err
	}
	return os.Rename(oldAbs, newAbs)
}

// safeLink uses os.Root.Link first, with a strictly containment-verified Windows fallback.
// If NTFS hard-link creation is denied (e.g. AppContainer sandbox or non-NTFS volume),
// it falls back to creating dest exclusively (O_CREATE|O_EXCL) with an identical copy of temp.
func safeLink(root *os.Root, oldRel, newRel string) error {
	err := root.Link(oldRel, newRel)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	oldAbs := filepath.Join(root.Name(), filepath.FromSlash(oldRel))
	newAbs := filepath.Join(root.Name(), filepath.FromSlash(newRel))
	if cErr := checkContained(root.Name(), oldAbs); cErr != nil {
		return err
	}
	if cErr := checkContained(root.Name(), newAbs); cErr != nil {
		return err
	}
	if cErr := checkComponents(root.Name(), filepath.Dir(oldAbs)); cErr != nil {
		return err
	}
	if cErr := checkComponents(root.Name(), filepath.Dir(newAbs)); cErr != nil {
		return err
	}
	if lErr := os.Link(oldAbs, newAbs); lErr == nil {
		return nil
	}
	// Fallback when hard links are disallowed by sandbox or filesystem: create dest with O_EXCL copy.
	src, oErr := root.Open(oldRel)
	if oErr != nil {
		return oErr
	}
	defer src.Close()
	return writeNew(root, newRel, src)
}

func writeNew(root *os.Root, name string, r io.Reader) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		err = errors.Join(err, root.Remove(name))
	}
	return err
}

func inputFile(root *os.Root, local string, kind string, suffix string) (*os.File, error) {
	if local == "" {
		return root.Open(filepath.Join("incoming", kind, "full"))
	}
	p, err := checkedLocalPath(local+suffix, false)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(filepath.Dir(local))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.Open(filepath.Base(p))
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(ErrUnsafePath, err, f.Close())
	}
	return f, nil
}

func hashSource(ctx context.Context, root *os.Root, local string) (sourceHashes, error) {
	hashes := make(sourceHashes)
	for _, file := range sqliteFiles {
		f, err := inputFile(root, local, file.kind, file.suffix)
		if errors.Is(err, os.ErrNotExist) && file.kind != FileDB {
			continue
		}
		if err != nil {
			return hashes, err
		}
		hashes[file.kind], err = fileDigest(ctx, f)
		if err != nil {
			return hashes, err
		}
	}
	return hashes, nil
}

func refreshSource(ctx context.Context, root *os.Root, info *snapshotInfo) error {
	var err error
	info.After, err = hashSource(ctx, root, info.SourcePath)
	if err != nil {
		return errors.Join(ErrSourceChanged, err)
	}
	for _, f := range sqliteFiles {
		if info.Before[f.kind] != info.After[f.kind] {
			return ErrSourceChanged
		}
	}
	return nil
}

func makeSnapshot(ctx context.Context, root *os.Root, info *snapshotInfo) error {
	var err error
	info.Before, err = hashSource(ctx, root, info.SourcePath)
	if err != nil {
		return stageError("hash original triplet", err)
	}
	if err := root.Mkdir("snapshot", 0700); err != nil {
		return stageError("create snapshot directory", err)
	}
	for _, file := range sqliteFiles {
		if info.Before[file.kind] == "" {
			continue
		}
		f, err := inputFile(root, info.SourcePath, file.kind, file.suffix)
		if err != nil {
			return stageError("open source file", err)
		}
		name := filepath.Join("snapshot", file.name)
		h := sha256.New()
		err = errors.Join(writeNew(root, name, io.TeeReader(contextReader{ctx, f}, h)), f.Close())
		if err != nil {
			return stageError("copy source file", err)
		}
		if hex.EncodeToString(h.Sum(nil)) != info.Before[file.kind] {
			return ErrSourceChanged
		}
	}
	if err := refreshSource(ctx, root, info); err != nil {
		return err
	}
	f, err := root.Open(filepath.Join("snapshot", "source.db"))
	if err != nil {
		return err
	}
	var header [32]byte
	_, err = io.ReadFull(f, header[:])
	_ = f.Close()
	if err != nil || string(header[:16]) != "SQLite format 3\x00" {
		return ErrInvalidSQLiteFile
	}
	info.WalMode = header[18] == 2 || header[19] == 2
	return nil
}

func openSnapshot(ctx context.Context, root *os.Root) (*sql.DB, error) {
	name := filepath.Join(root.Name(), "snapshot", "source.db")
	if err := checkComponents(root.Name(), name); err != nil {
		return nil, err
	}
	database, err := db.OpenLegacyReadOnly(ctx, name)
	if err != nil {
		return nil, errors.Join(ErrCorruptSQLite, err)
	}
	if _, err := database.ExecContext(ctx, "PRAGMA trusted_schema = OFF"); err != nil {
		_ = database.Close()
		return nil, err
	}
	if err := checkIntegrity(ctx, database); err != nil {
		_ = database.Close()
		return nil, errors.Join(ErrCorruptSQLite, err)
	}
	return database, nil
}

func checkIntegrity(ctx context.Context, q queryer) error {
	rows, err := q.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return err
		}
		if result != "ok" {
			return ErrCorruptSQLite
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != 1 {
		return ErrCorruptSQLite
	}
	return nil
}

// safeRelative applies both Unix and Windows rules even when the importer runs on Linux.
func safeRelative(raw string) (string, error) {
	p := strings.ReplaceAll(raw, `\`, "/")
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, ":\x00") {
		return "", ErrUnsafePath
	}
	for _, part := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		trimmed := strings.TrimRight(part, " .")
		stem := strings.ToUpper(strings.SplitN(trimmed, ".", 2)[0])
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return "", ErrUnsafePath
		}
		if part == "" || trimmed != part || trimmed == "." || trimmed == ".." ||
			((strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && strings.Contains("123456789¹²³", strings.TrimPrefix(strings.TrimPrefix(stem, "COM"), "LPT")) &&
				len([]rune(stem)) == 4) {
			return "", ErrUnsafePath
		}
	}
	name := filepath.Clean(filepath.FromSlash(p))
	if !filepath.IsLocal(name) {
		return "", ErrUnsafePath
	}
	return name, nil
}

func extractAssets(ctx context.Context, root *os.Root) (string, error) {
	f, err := root.Open(filepath.Join("incoming", FileAssetsZIP, "full"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return "", err
	}
	z, err := zip.NewReader(f, stat.Size())
	if errors.Is(err, zip.ErrInsecurePath) {
		return "", ErrUnsafePath
	}
	if err != nil {
		return "", err
	}
	if err := root.Mkdir("assets", 0700); err != nil {
		return "", err
	}
	assets, err := root.OpenRoot("assets")
	if err != nil {
		return "", err
	}
	defer assets.Close()
	for _, entry := range z.File {
		name, err := safeRelative(entry.Name)
		// DOS attributes can declare a reparse point independently of ZIP host OS.
		if err != nil || entry.ExternalAttrs&0x400 != 0 || (!entry.Mode().IsRegular() && !entry.FileInfo().IsDir()) {
			return "", ErrUnsafePath
		}
		if entry.FileInfo().IsDir() {
			if err := assets.MkdirAll(name, 0700); err != nil {
				return "", err
			}
			continue
		}
		if err := assets.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return "", err
		}
		parentPath := filepath.Join(assets.Name(), filepath.Dir(name))
		if err := checkComponents(assets.Name(), parentPath); err != nil {
			return "", err
		}
		parent, err := resolvePath(parentPath)
		if err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(assets.Name(), parent); err != nil || rel != "." {
			if err := checkContained(assets.Name(), parent); err != nil {
				return "", err
			}
		}
		r, err := entry.Open()
		if err != nil {
			return "", err
		}
		if err := errors.Join(writeNew(assets, name, contextReader{ctx, r}), r.Close()); err != nil {
			return "", err
		}
	}
	// Archives commonly wrap files in an assets/ directory.
	wrapped := filepath.Join(assets.Name(), "assets")
	if info, err := os.Stat(wrapped); err == nil && info.IsDir() {
		entries, err := os.ReadDir(assets.Name())
		if err != nil {
			return "", err
		}
		if len(entries) == 1 {
			return wrapped, nil
		}
	}
	return assets.Name(), nil
}

func (s *Service) SnapshotAndPreflight(ctx context.Context, jobID string, opts LocalOptions) (*Preflight, error) {
	ctx, finish, err := s.start(ctx, jobID)
	if err != nil {
		return nil, err
	}
	defer finish()
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	switch job.Status {
	case StatusCreated, StatusUploading, StatusSnapshotted, StatusPreflightOK, StatusPreflightFailed:
	default:
		return nil, ErrInvalidState
	}
	var info snapshotInfo
	started := s.now()
	var pre *Preflight
	var root *os.Root
	var scratchStarted bool
	fail := func(cause error) (*Preflight, error) {
		clean := context.WithoutCancel(ctx)
		code := errorCode(cause, "IMPORT_PREFLIGHT_FAILED")
		report := newReport(jobID, started, info.sourceReport(job.SourceKind, job.SchemaVersion))
		report.Status, report.ErrorCode, report.CompletedAt = StatusPreflightFailed, code, s.now()
		if pre != nil {
			report.Source, report.Warnings = pre.Source, pre.Warnings
		}
		var cleanupErr error
		if scratchStarted {
			for _, name := range snapshotScratch {
				cleanupErr = errors.Join(cleanupErr, root.RemoveAll(name))
			}
		}
		if ctx.Err() != nil {
			report.Status = StatusCancelled
			report.ErrorCode = errorCode(ctx.Err(), "IMPORT_CANCELLED")
			cause = errors.Join(cause, ctx.Err())
			if root != nil {
				cleanupErr = errors.Join(cleanupErr, root.Close(), s.removeJob(jobID))
			}
		}
		stateErr := s.saveResult(clean, jobID, report, pre, "", report.Status == StatusCancelled)
		s.progress(jobID, report.Status, string(report.Status), "", 100)
		return pre, errors.Join(cause, stateErr, cleanupErr)
	}
	root, err = s.openJob(jobID)
	if err != nil {
		return fail(err)
	}
	defer root.Close()
	if job.Mode == ModeLocalPath {
		path, err := checkedLocalPath(opts.DBPath, false)
		if err != nil {
			return fail(stageError("validate source database path", err))
		}
		info.SourcePath = path
		if checkContained(root.Name(), path) == nil {
			return fail(ErrUnsafePath)
		}
		if opts.AssetsDir != "" {
			info.AssetsDir, err = checkedLocalPath(opts.AssetsDir, true)
			if err != nil {
				return fail(err)
			}
			if info.AssetsDir == root.Name() || checkContained(root.Name(), info.AssetsDir) == nil {
				return fail(ErrUnsafePath)
			}
		}
	} else if opts != (LocalOptions{}) {
		return fail(ErrInvalidRequest)
	}
	scratchStarted = true
	for _, name := range snapshotScratch {
		if err := root.RemoveAll(name); err != nil {
			return fail(err)
		}
	}
	if job.Mode == ModeUpload {
		for _, kind := range []string{FileDB, FileWAL, FileSHM, FileAssetsZIP} {
			if err := assembleUpload(ctx, root, kind); err != nil {
				return fail(err)
			}
		}
		if _, err := root.Stat(filepath.Join("incoming", FileDB, "full")); errors.Is(err, os.ErrNotExist) {
			return fail(ErrIncompleteUpload)
		} else if err != nil {
			return fail(err)
		}
		info.AssetsDir, err = extractAssets(ctx, root)
		if err != nil {
			return fail(err)
		}
	}
	s.progress(jobID, job.Status, "snapshot", "", 10)
	if err := makeSnapshot(ctx, root, &info); err != nil {
		return fail(err)
	}
	if err := writeJSON(root, "source.json", info); err != nil {
		return fail(err)
	}
	if err := s.state(ctx, jobID, StatusSnapshotted, "", false); err != nil {
		return fail(err)
	}
	s.progress(jobID, StatusSnapshotted, "preflight", "", 40)
	legacy, err := openSnapshot(ctx, root)
	if err != nil {
		return fail(err)
	}
	defer legacy.Close()
	schema, err := inspect(ctx, legacy, info.Before[FileDB])
	if err != nil {
		_ = legacy.Close()
		return fail(err)
	}
	if err := schema.matchPriorFingerprint(ctx, s.store.Reader()); err != nil {
		_ = legacy.Close()
		return fail(err)
	}
	pre, err = s.preflight(ctx, legacy, schema, info)
	if err != nil {
		_ = legacy.Close()
		return fail(err)
	}
	report := newReport(jobID, started, pre.Source)
	report.Status, report.Warnings = StatusPreflightOK, pre.Warnings
	if err := s.saveResult(ctx, jobID, report, pre, schema.fingerprint, false); err != nil {
		_ = legacy.Close()
		return fail(err)
	}
	s.progress(jobID, StatusPreflightOK, "preflight_ok", "", 100)
	return pre, nil
}

var snapshotScratch = []string{"snapshot", "assets", "source.json", "source.json.partial"}

func newReport(jobID string, started time.Time, source SourceReport) *Report {
	report := &Report{ReportVersion: "1.0", JobID: jobID, VerificationTier: "L1_SYNTHETIC_OR_L3_REAL_COPY",
		StartedAt: started, Source: source, Summary: make(map[string]*Counts), PolicyExclusions: make(map[string]int),
		ExtensionsArchived: ExtensionReport{UnknownTables: []ExtensionTableCount{}, UnknownColumns: []ExtensionColumnCount{},
			UnknownPayloadKeys: []ExtensionPayloadCount{}, Counts: make(map[string]int)}, Warnings: []Warning{}}
	for _, entity := range []string{"users", "notes", "comments", "links", "commentRelations", "attachments", "reactions", "shares", "tags", "tagStyles", "savedFilters"} {
		report.Summary[entity] = &Counts{}
	}
	return report
}

func (s *Service) persistResult(ctx context.Context, conn *sql.Conn, jobID string, report *Report, pre *Preflight, fingerprint string, finished bool) error {
	reportJSON, err := jsonText(report)
	if err != nil {
		return err
	}
	var preJSON any
	if report.Status == StatusPreflightFailed {
		preJSON = "{}"
	}
	if pre != nil {
		preJSON, err = jsonText(pre)
		if err != nil {
			return err
		}
	}
	var end any
	now := s.now().UnixMilli()
	if finished {
		end = now
	}
	hashes, err := jsonText(report.Source.SourceFileChecksums)
	if err != nil {
		return err
	}
	dbSHA, _ := report.Source.SourceFileChecksums["dbSha256Before"].(string)
	_, err = conn.ExecContext(ctx, `UPDATE import_jobs SET status=?,report_json=?,dry_run_summary_json=COALESCE(?,dry_run_summary_json),error_message=?,
		source_kind=?,source_schema_ver=?,source_db_sha256=?,source_hashes_json=?,source_wal_present=?,
		source_fingerprint=COALESCE(NULLIF(?,''),source_fingerprint),updated_at_ms=?,finished_at_ms=? WHERE id=?`,
		report.Status, reportJSON, preJSON, report.ErrorCode, report.Source.DetectedProduct, report.Source.DetectedSchemaVersion, dbSHA, hashes,
		report.Source.WalFileProvided, fingerprint, now, end, jobID)
	return err
}

func (s *Service) saveResult(ctx context.Context, jobID string, report *Report, pre *Preflight, fp string, finished bool) error {
	return s.store.WithWriteTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		return s.persistResult(ctx, conn, jobID, report, pre, fp, finished)
	})
}

func openAsset(root, reference string) (*os.File, error) {
	if reference == "" {
		return nil, os.ErrNotExist
	}
	ref := strings.ReplaceAll(reference, `\`, "/")
	if strings.HasPrefix(ref, "//") || strings.ContainsRune(ref, 0) {
		return nil, ErrUnsafePath
	}
	segments := strings.Split(ref, "/")
	for _, seg := range segments {
		if strings.TrimRight(seg, " ") == ".." {
			return nil, ErrUnsafePath
		}
	}
	absolute := strings.HasPrefix(ref, "/") || (len(ref) >= 3 && ref[1:3] == ":/")
	if absolute {
		if len(ref) >= 3 && ref[1:3] == ":/" {
			ref = ref[2:]
		}
		if strings.Contains(ref, ":") {
			return nil, ErrUnsafePath
		}
		i := strings.LastIndex(strings.ToLower(ref), "/assets/")
		if i < 0 {
			return nil, os.ErrNotExist
		}
		ref = ref[i+len("/assets/"):]
	}
	name, err := safeRelative(strings.TrimPrefix(ref, "./"))
	if err != nil {
		return nil, err
	}
	if root == "" {
		return nil, os.ErrNotExist
	}
	resolvedRoot, err := checkedLocalPath(root, true)
	if err != nil {
		return nil, err
	}
	assets, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return nil, err
	}
	defer assets.Close()
	candidates := []string{name}
	if strings.HasPrefix(strings.ToLower(filepath.ToSlash(name)), "assets/") {
		candidates = append(candidates, filepath.FromSlash(filepath.ToSlash(name)[len("assets/"):]))
	}
	for _, candidate := range candidates {
		path := filepath.Join(resolvedRoot, candidate)
		if err := checkComponents(resolvedRoot, path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		resolved, err := resolvePath(path)
		if err != nil {
			return nil, err
		}
		if err := checkContained(resolvedRoot, resolved); err != nil {
			return nil, err
		}
		entry, err := assets.Stat(candidate)
		if err != nil {
			return nil, err
		}
		if !entry.Mode().IsRegular() {
			return nil, ErrUnsafePath
		}
		f, err := assets.Open(candidate)
		if err != nil {
			return nil, err
		}
		opened, err := f.Stat()
		if err != nil || !opened.Mode().IsRegular() || !os.SameFile(entry, opened) {
			return nil, errors.Join(ErrUnsafePath, err, f.Close())
		}
		return f, nil
	}
	return nil, os.ErrNotExist
}

func stageError(stage string, err error) error { return fmt.Errorf("migration %s: %w", stage, err) }
