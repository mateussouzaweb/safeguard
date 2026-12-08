package repository

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const WorkspaceLockFile = "safeguard.lock"

var ErrNotInitialized = errors.New("backup repository has not been initialized")

// Workspace holds the lock for a project's backup directory.
type Workspace struct {
	project string
	dir     string
	lock    *os.File
}

func LockWorkspace(project, path string) (*Workspace, error) {
	directory := filepath.Clean(path)
	if !filepath.IsAbs(directory) {
		directory = filepath.Join(project, directory)
	}
	info, err := os.Lstat(directory)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("backup path must not be a symlink")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(directory, WorkspaceLockFile), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, errors.New("backup operation failed or is already running")
	}
	return &Workspace{project: project, dir: directory, lock: lock}, nil
}

func (workspace *Workspace) Close() error {
	return workspace.lock.Close()
}

func (workspace *Workspace) repositoryPath() string {
	return filepath.Join(workspace.dir, repositoryDirectory)
}

type Session struct {
	Repository Repository
	Location   string
	cleanup    func()
}

func (workspace *Workspace) Open(config Config, creating bool, input io.Reader, prompts io.Writer) (Session, error) {
	directory := workspace.repositoryPath()
	if config.Type == DirectoryType {
		directory = workspace.dir
	}
	repo := config.Open(directory, "", "")
	if !creating {
		initialized, err := repo.Initialized()
		if err != nil {
			return Session{}, err
		}
		if !initialized {
			return Session{}, ErrNotInitialized
		}
	}
	password, cleanup, err := config.passwordFile(input, prompts)
	if err != nil {
		return Session{}, err
	}
	identity, err := LoadIdentity(workspace.dir, filepath.Base(workspace.project), config.Namespace, repo, creating)
	if err != nil {
		cleanup()
		return Session{}, err
	}
	return Session{Repository: config.Open(directory, password, identity.Identity), Location: config.Location(), cleanup: cleanup}, nil
}

func (session Session) Close() {
	session.cleanup()
}

// MirrorSource returns the files and directories needed to restore a workspace.
func (workspace *Workspace) MirrorSource(repo Repository) (Mirror, error) {
	if flat, ok := repo.(interface{ StageMirror(string) error }); ok {
		stage, err := os.MkdirTemp(workspace.dir, ".safeguard-mirror-")
		if err != nil {
			return Mirror{}, err
		}
		mirror := Mirror{Root: stage, All: true, workspace: workspace.dir}
		if err := flat.StageMirror(stage); err != nil {
			mirror.Close()
			return Mirror{}, err
		}
		return mirror, nil
	}
	if info, err := os.Lstat(workspace.repositoryPath()); err != nil || !info.IsDir() {
		return Mirror{}, errors.New("sync requires a local repository directory")
	}
	if info, err := os.Lstat(filepath.Join(workspace.dir, SafeguardFile)); err != nil || !info.Mode().IsRegular() {
		return Mirror{}, errors.New("sync requires a regular safeguard.json file")
	}
	return describeMirror(workspace.dir, repo), nil
}
