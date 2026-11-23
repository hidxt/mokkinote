package migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type uploadConfig struct {
	TotalChunks    int
	ExpectedSHA256 string
}

func validUpload(kind string, total int) bool {
	switch kind {
	case FileDB, FileWAL, FileSHM, FileAssetsZIP:
		return total > 0
	}
	return false
}

func validDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

func (s *Service) withUpload(ctx context.Context, jobID string, fn func(context.Context, *os.Root) error) error {
	ctx, finish, err := s.start(ctx, jobID)
	if err != nil {
		return err
	}
	defer finish()
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	if job.Mode != ModeUpload {
		return ErrInvalidState
	}
	switch job.Status {
	case StatusCreated, StatusUploading, StatusPreflightFailed, StatusPreflightOK, StatusSnapshotted:
	default:
		return ErrInvalidState
	}
	root, err := s.openJob(jobID)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := fn(ctx, root); err != nil {
		return err
	}
	if job.Status != StatusUploading {
		if err := s.state(ctx, jobID, StatusUploading, "", false); err != nil {
			return err
		}
	}
	s.progress(jobID, StatusUploading, "uploading", "", 0)
	return nil
}

func configureUpload(root *os.Root, kind string, total int, expected string) error {
	dir := filepath.Join("incoming", kind)
	if err := root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	cfgName := filepath.Join(dir, "config.json")
	var cfg uploadConfig
	err := readJSON(root, cfgName, &cfg)
	if err == nil {
		if cfg.TotalChunks != total || (expected != "" && cfg.ExpectedSHA256 != "" && expected != cfg.ExpectedSHA256) {
			return ErrInvalidRequest
		}
		if expected == "" || expected == cfg.ExpectedSHA256 {
			return nil
		}
		if err := root.Remove(filepath.Join(dir, "full")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeJSON(root, cfgName, uploadConfig{total, expected})
}

// InitUpload registers the optional full-file checksum used by the upload API.
func (s *Service) InitUpload(ctx context.Context, jobID, fileKind string, totalChunks int, fileSHA256 string) error {
	if !validUpload(fileKind, totalChunks) || !validDigest(fileSHA256) {
		return ErrInvalidRequest
	}
	return s.withUpload(ctx, jobID, func(_ context.Context, root *os.Root) error {
		return configureUpload(root, fileKind, totalChunks, strings.ToLower(fileSHA256))
	})
}

// UploadChunk accepts zero-based chunks. An identical retry is safe after a process restart.
func (s *Service) UploadChunk(ctx context.Context, jobID, fileKind string, chunkIndex, totalChunks int, chunkSHA256 string, data []byte) error {
	if !validUpload(fileKind, totalChunks) || chunkIndex < 0 || chunkIndex >= totalChunks || len(data) > ChunkSize ||
		(chunkIndex+1 < totalChunks && len(data) != ChunkSize) || (totalChunks > 1 && len(data) == 0) {
		return ErrInvalidRequest
	}
	if !strings.EqualFold(chunkSHA256, shaBytes(data)) {
		return ErrChunkChecksum
	}
	return s.withUpload(ctx, jobID, func(ctx context.Context, root *os.Root) error {
		if err := configureUpload(root, fileKind, totalChunks, ""); err != nil {
			return err
		}
		part := filepath.Join("incoming", fileKind, fmt.Sprintf("%08d.part", chunkIndex))
		f, err := root.Open(part)
		if err == nil {
			sum, err := fileDigest(ctx, f)
			if err != nil {
				return err
			}
			if sum != shaBytes(data) {
				return ErrChunkChecksum
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		tmp := part + ".partial"
		if err := root.RemoveAll(tmp); err != nil {
			return err
		}
		if err := writeNew(root, tmp, contextReader{ctx, bytes.NewReader(data)}); err != nil {
			return err
		}
		return safeRename(root, tmp, part)
	})
}

func (s *Service) CompleteUpload(ctx context.Context, jobID, fileKind string) error {
	if !validUpload(fileKind, 1) {
		return ErrInvalidRequest
	}
	return s.withUpload(ctx, jobID, func(ctx context.Context, root *os.Root) error {
		if _, err := root.Stat(filepath.Join("incoming", fileKind, "config.json")); errors.Is(err, os.ErrNotExist) {
			return ErrIncompleteUpload
		} else if err != nil {
			return err
		}
		return assembleUpload(ctx, root, fileKind)
	})
}

func assembleUpload(ctx context.Context, root *os.Root, kind string) error {
	dir := filepath.Join("incoming", kind)
	var cfg uploadConfig
	err := readJSON(root, filepath.Join(dir, "config.json"), &cfg)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !validUpload(kind, cfg.TotalChunks) {
		return ErrIncompleteUpload
	}
	name := filepath.Join(dir, "full")
	if f, err := root.Open(name); err == nil {
		if cfg.ExpectedSHA256 == "" {
			return f.Close()
		}
		sum, err := fileDigest(ctx, f)
		if err != nil {
			return err
		}
		if sum != cfg.ExpectedSHA256 {
			return ErrChunkChecksum
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp := name + ".partial"
	if err := root.RemoveAll(tmp); err != nil {
		return err
	}
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = func() error {
		for i := 0; i < cfg.TotalChunks; i++ {
			part, err := root.Open(filepath.Join(dir, fmt.Sprintf("%08d.part", i)))
			if errors.Is(err, os.ErrNotExist) {
				return ErrIncompleteUpload
			}
			if err != nil {
				return err
			}
			n, err := io.Copy(io.MultiWriter(out, h), contextReader{ctx, part})
			if err := errors.Join(err, part.Close()); err != nil {
				return err
			}
			if n > ChunkSize || (i+1 < cfg.TotalChunks && n != ChunkSize) || (n == 0 && cfg.TotalChunks > 1) {
				return ErrIncompleteUpload
			}
		}
		if cfg.ExpectedSHA256 != "" && hex.EncodeToString(h.Sum(nil)) != cfg.ExpectedSHA256 {
			return ErrChunkChecksum
		}
		return out.Sync()
	}()
	if err := errors.Join(err, out.Close()); err != nil {
		return errors.Join(err, root.Remove(tmp))
	}
	return safeRename(root, tmp, name)
}
