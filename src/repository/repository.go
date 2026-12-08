package repository

import "time"

const CurrentBackup = "current"

// CaptureStager lets storage prepare a staging directory on its own filesystem.
type CaptureStager interface {
	StageCapture() (string, error)
}

// CaptureMetadataStore stores recovery metadata outside the backup artifacts.
type CaptureMetadataStore interface {
	CaptureWithMetadata(source string, policy RetentionPolicy, metadata []byte) error
	RestoreMetadata() ([]byte, error)
}

// Repository manages the snapshots stored in a local backup repository.
type Repository interface {
	Initialized() (bool, error)
	Initialize() error
	Capture(source string, policy RetentionPolicy) error
	Verify() error
	Snapshots() ([]SnapshotEntry, error)
	Inspect(id string) (SnapshotInspection, error)
	Restore(id, destination string) error
	// TransientPaths returns paths relative to the repository root.
	TransientPaths() (files, directories []string)
}

type SnapshotEntry struct {
	ID       string           `json:"id"`
	Time     *time.Time       `json:"time"`
	Hostname string           `json:"hostname,omitempty"`
	Paths    []string         `json:"paths,omitempty"`
	Tags     []string         `json:"tags,omitempty"`
	Summary  *SnapshotSummary `json:"summary,omitempty"`
}

type SnapshotSummary struct {
	TotalFiles *uint64 `json:"total_files_processed,omitempty"`
	TotalBytes *uint64 `json:"total_bytes_processed,omitempty"`
}

type RetentionPolicy string

const (
	RetainNone        RetentionPolicy = "none"
	RetainAll         RetentionPolicy = "all"
	RetainLastThree   RetentionPolicy = "last-three"
	RetainDailyWeekly RetentionPolicy = "daily-weekly"
)

func (policy RetentionPolicy) Valid() bool {
	return policy == RetainAll || policy == RetainLastThree || policy == RetainDailyWeekly
}

type RestoreStatistics struct {
	Size  *uint64 `json:"size_bytes"`
	Count uint64  `json:"entries"`
}

type InspectedFile struct {
	Type        string     `json:"type"`
	Path        string     `json:"path"`
	Permissions string     `json:"permissions"`
	UID         uint32     `json:"uid"`
	GID         uint32     `json:"gid"`
	Size        *uint64    `json:"size_bytes,omitempty"`
	Modified    *time.Time `json:"modified,omitempty"`
}

type SnapshotInspection struct {
	Snapshot SnapshotEntry     `json:"snapshot"`
	Restore  RestoreStatistics `json:"restore_statistics"`
	Files    []InspectedFile   `json:"files_and_directories"`
}
