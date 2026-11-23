// Package migration imports legacy mymemos and chouchou SQLite snapshots.
package migration

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/hidxt/mokkinote/internal/attachments"
)

type Status string

const (
	StatusCreated         Status = "created"
	StatusUploading       Status = "uploading"
	StatusSnapshotted     Status = "snapshotted"
	StatusPreflightOK     Status = "preflight_ok"
	StatusPreflightFailed Status = "preflight_failed"
	StatusRunning         Status = "running"
	StatusCompleted       Status = "completed"
	StatusFailed          Status = "failed"
	StatusRolledBack      Status = "rolled_back"
	StatusCancelled       Status = "cancelled"

	ModeUpload    = "upload"
	ModeLocalPath = "local_path"
	FileDB        = "db"
	FileWAL       = "wal"
	FileSHM       = "shm"
	FileAssetsZIP = "assets_zip"
	ChunkSize     = 4 << 20

	MapToAdmin           = "map_to_admin"
	CreateLockedUsers    = "create_locked_users"
	DisableAllShares     = "disable_all"
	PreserveActiveShares = "preserve_active"
	SkipExisting         = "skip_existing"

	WarningWALMissing     = "WAL_SIDECAR_MISSING_WARNING"
	StageAfterStaging     = "after_staging"
	StageAfterDBWrites    = "after_db_writes"
	StageAfterFilePublish = "after_file_publish"
	StageBeforeCommit     = "before_commit"
)

var (
	ErrNotFound            = errors.New("IMPORT_JOB_NOT_FOUND")
	ErrForbidden           = errors.New("IMPORT_ADMIN_REQUIRED")
	ErrInvalidRequest      = errors.New("INVALID_IMPORT_REQUEST")
	ErrInvalidState        = errors.New("INVALID_IMPORT_JOB_STATE")
	ErrInvalidSQLiteFile   = errors.New("INVALID_SQLITE_FILE")
	ErrCorruptSQLite       = errors.New("CORRUPT_SQLITE_FILE")
	ErrUnsupportedSchema   = errors.New("UNSUPPORTED_LEGACY_SCHEMA: upgrade the source to mymemos 0.22 or newer")
	ErrSourceChanged       = errors.New("IMPORT_SOURCE_CHANGED")
	ErrUnsafePath          = errors.New("UNSAFE_IMPORT_PATH")
	ErrChunkChecksum       = errors.New("IMPORT_CHUNK_SHA256_MISMATCH")
	ErrIncompleteUpload    = errors.New("INCOMPLETE_IMPORT_UPLOAD")
	ErrWALAcknowledgement  = errors.New(WarningWALMissing)
	ErrOperationInProgress = attachments.ErrOperationInProgress
)

type CreateJobRequest struct {
	Mode string `json:"mode"`
}

type LocalOptions struct {
	DBPath    string `json:"dbPath"`
	AssetsDir string `json:"assetsDir,omitempty"`
}

type UserMapping struct {
	LegacyUserID int64  `json:"legacyUserId"`
	TargetMode   string `json:"targetMode"`
	TargetUserID string `json:"targetUserId,omitempty"`
}

type ExecuteOptions struct {
	AcknowledgeWalWarning bool          `json:"acknowledgeWalWarning"`
	AccountMapping        string        `json:"accountMapping,omitempty"`
	UserMappings          []UserMapping `json:"userMappings,omitempty"`
	SharePolicy           string        `json:"sharePolicy,omitempty"`
	ConflictPolicy        string        `json:"conflictPolicy,omitempty"`
	DuplicatePolicy       string        `json:"duplicatePolicy,omitempty"`
}

type Job struct {
	ID                string     `json:"jobId"`
	Mode              string     `json:"mode"`
	InitiatedBy       string     `json:"initiatedBy"`
	Status            Status     `json:"status"`
	SourceKind        string     `json:"detectedProduct"`
	SchemaVersion     string     `json:"detectedSchemaVersion,omitempty"`
	SourceFingerprint string     `json:"sourceFingerprint,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	FinishedAt        *time.Time `json:"finishedAt,omitempty"`
	ErrorCode         string     `json:"errorCode,omitempty"`
	Preflight         *Preflight `json:"preflight,omitempty"`
	Progress          *Progress  `json:"progress,omitempty"`
}

type LegacyUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Role     string `json:"role"`
}

type Preflight struct {
	Source                 SourceReport        `json:"source"`
	WalMissingWarning      bool                `json:"walMissingWarning"`
	Warnings               []Warning           `json:"warnings"`
	TableCounts            map[string]int      `json:"tableCounts"`
	UnknownColumns         map[string][]string `json:"unknownColumns"`
	UnknownTables          []string            `json:"unknownTables"`
	Users                  []LegacyUser        `json:"users"`
	ExistingEntityCount    int                 `json:"existingEntityCount"`
	OrphanCount            int                 `json:"orphanCount"`
	MissingAttachmentCount int                 `json:"missingAttachmentCount"`
}

type Progress struct {
	JobID   string `json:"jobId"`
	Status  Status `json:"status"`
	Stage   string `json:"stage"`
	Entity  string `json:"currentEntity,omitempty"`
	Percent int    `json:"progressPercent"`
}

type SourceReport struct {
	DetectedProduct               string         `json:"detectedProduct"`
	DetectedSchemaVersion         string         `json:"detectedSchemaVersion"`
	WalModeDetected               bool           `json:"walModeDetected"`
	WalFileProvided               bool           `json:"walFileProvided"`
	WalMissingWarningAcknowledged bool           `json:"walMissingWarningAcknowledged"`
	SourceFilesVerifiedReadOnly   bool           `json:"sourceFilesVerifiedReadOnly"`
	SourceFileChecksums           map[string]any `json:"sourceFileChecksums"`
}

type Counts struct {
	SourceCount            int `json:"sourceCount"`
	ImportedCount          int `json:"imported"`
	SkippedIdempotentCount int `json:"skippedIdempotent"`
	QuarantinedOrphanCount int `json:"quarantinedOrphan"`
	// Policy-only rows are accounted for in PolicyExclusions or in the archive breakdown.
	SkippedByPolicy       int            `json:"skippedByPolicy"`
	ModifiedInTargetCount int            `json:"modifiedInTargetCount,omitempty"`
	ImportedDisabled      int            `json:"importedDisabled,omitempty"`
	Breakdown             map[string]int `json:"breakdown,omitempty"`
}

type Warning struct {
	Code   string `json:"code"`
	Count  int    `json:"count"`
	Detail string `json:"detail"`
}

func newWarning(code string, count int) Warning {
	details := map[string]string{
		WarningWALMissing:                "The SQLite header indicates WAL mode. A WAL sidecar was absent, so recent writes may be missing.",
		"MISSING_ATTACHMENT_BLOB":        "Attachment bytes were unavailable. The import preserved the attachment metadata.",
		"MISSING_LOCAL_ATTACHMENT":       "An asset file was missing or unexpectedly empty. The import preserved the attachment metadata.",
		"UNSAFE_LOCAL_ATTACHMENT_PATH":   "An asset reference failed the containment checks.",
		"UNSAFE_EXTERNAL_ATTACHMENT_URL": "An external attachment did not have a valid HTTP or HTTPS URL.",
		"UNKNOWN_ATTACHMENT_STORAGE":     "The import archived an attachment with an unrecognized storage mode.",
		"ATTACHMENT_SIZE_MISMATCH":       "The actual attachment length differed from the legacy size.",
		"DETACHED_ATTACHMENT":            "An attachment was preserved without a top-level note association.",
		"MALFORMED_LEGACY_JSON":          "The import recovered a row with an invalid JSON field.",
		"NOTE_PROPERTY_MISMATCH":         "A legacy note property differed from the Markdown parser's result.",
		"ORPHAN_CREATOR_MAPPED_TO_ADMIN": "The import assigned rows with a missing legacy creator to the initiating administrator.",
		"SHARE_TOKEN_COLLISION":          "The import disabled a share whose legacy token collided with an existing share.",
	}
	return Warning{Code: code, Count: count, Detail: details[code]}
}

type ExtensionTableCount struct {
	TableName string `json:"tableName"`
	RowCount  int    `json:"rowCount"`
}

type ExtensionColumnCount struct {
	TableName       string `json:"tableName"`
	ColumnName      string `json:"columnName"`
	NonNullRowCount int    `json:"nonNullRowCount"`
}

type ExtensionPayloadCount struct {
	TableName string `json:"tableName"`
	Key       string `json:"key"`
	RowCount  int    `json:"rowCount"`
}

type ExtensionReport struct {
	UnknownTables      []ExtensionTableCount   `json:"unknownTables"`
	UnknownColumns     []ExtensionColumnCount  `json:"unknownColumns"`
	UnknownPayloadKeys []ExtensionPayloadCount `json:"unknownPayloadKeys"`
	Counts             map[string]int          `json:"counts"`
}

type Report struct {
	ReportVersion         string                `json:"reportVersion"`
	JobID                 string                `json:"jobId"`
	Status                Status                `json:"status"`
	VerificationTier      string                `json:"verificationTier"`
	StartedAt             time.Time             `json:"startedAt"`
	CompletedAt           time.Time             `json:"completedAt"`
	Source                SourceReport          `json:"source"`
	Summary               map[string]*Counts    `json:"summary"`
	PolicyExclusions      map[string]int        `json:"policyExclusions"`
	IntegrityVerification IntegrityVerification `json:"integrityVerification"`
	ExtensionsArchived    ExtensionReport       `json:"extensionsArchived"`
	SecurityActions       SecurityActions       `json:"securityActions"`
	Warnings              []Warning             `json:"warnings"`
	ErrorCode             string                `json:"errorCode,omitempty"`
}

type IntegrityVerification struct {
	TargetIntegrityCheck            string `json:"targetIntegrityCheck"`
	TargetForeignKeyCheckViolations int    `json:"targetForeignKeyCheckViolations"`
	ContentHashSampleCount          int    `json:"contentHashSampleCount"`
	ContentHashMatchedCount         int    `json:"contentHashMatchedCount"`
	AttachmentBytesVerifiedCount    int    `json:"attachmentBytesVerifiedCount"`
	AttachmentBytesMismatchCount    int    `json:"attachmentBytesMismatchCount"`
}

type SecurityActions struct {
	LegacyTokensDiscarded              bool     `json:"legacyTokensDiscarded"`
	LegacyPasswordsDiscarded           bool     `json:"legacyPasswordsDiscarded"`
	LegacyTwoFactorRequiresRebindCount int      `json:"legacyTwoFactorRequiresRebindCount"`
	LegacyAdditionalScriptRemoved      bool     `json:"legacyAdditionalScriptRemoved"`
	RedactedExternalSecrets            []string `json:"redactedExternalSecrets"`
}

func jsonText(value any) (string, error) {
	data, err := json.Marshal(value)
	return string(data), err
}
