package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

type SavedUploadStatus struct {
	Available bool
	Pending   int
	Error     string
}

type uploadQueueHeader struct {
	Version int
	Options UploadOptions
	Items   []UploadWorkItem
}

type uploadCheckpoint struct {
	Path       string   `json:",omitempty"`
	MediaKey   string   `json:",omitempty"`
	AlbumPaths []string `json:",omitempty"`
}

// The first line is an atomic snapshot. Later lines are flushed individually
// before any local cleanup. A partially written final line can be replayed via
// the remote duplicate check, while malformed complete records are rejected.
type uploadQueue struct {
	path      string
	lock      *flock.Flock
	file      *os.File
	header    uploadQueueHeader
	completed map[string]string
	inAlbum   map[string]bool
}

func lockUploadQueue(path string) (*uploadQueue, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock := flock.New(path + ".lock")
	acquired, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, errors.New("another GoToHP instance is using the saved queue")
	}
	return &uploadQueue{path: path, lock: lock, completed: make(map[string]string), inAlbum: make(map[string]bool)}, nil
}

func (q *uploadQueue) close() {
	if q.file != nil {
		_ = q.file.Close()
		q.file = nil
	}
	_ = q.lock.Unlock()
}

func (q *uploadQueue) create(items []UploadWorkItem, opts UploadOptions) error {
	if _, err := os.Stat(q.path); err == nil {
		return errors.New("resume or discard the saved upload queue before starting a new batch")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if opts.Api.Account == "" {
		return errors.New("select an account before starting an upload")
	}
	opts.Api.Proxy = "" // The configured proxy may include credentials.
	q.header = uploadQueueHeader{Version: 1, Items: items, Options: opts}
	data, err := json.Marshal(q.header)
	if err != nil {
		return err
	}
	if err := writeConfigAtomically(q.path, append(data, '\n')); err != nil {
		return err
	}
	q.file, err = os.OpenFile(q.path, os.O_WRONLY|os.O_APPEND, 0)
	return err
}

func (q *uploadQueue) load() error {
	file, err := os.OpenFile(q.path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	q.file = file
	reader := bufio.NewReader(file)
	line, err := reader.ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &q.header) != nil || q.header.Version != 1 || q.header.Options.Api.Account == "" {
		return errors.New("invalid or unsupported saved upload queue")
	}
	position := int64(len(line))
	paths := make(map[string]bool, len(q.header.Items))
	for _, item := range q.header.Items {
		path := uploadWorkPrimaryPath(item)
		if !filepath.IsAbs(path) || paths[path] {
			return errors.New("invalid item in saved upload queue")
		}
		paths[path] = true
		for _, path := range uploadWorkPaths(item) {
			if !filepath.IsAbs(path) {
				return errors.New("invalid component path in saved upload queue")
			}
		}
	}
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			if len(line) > 0 {
				if err := file.Truncate(position); err != nil {
					return err
				}
			}
			_, err = file.Seek(position, io.SeekStart)
			return err
		}
		if err != nil {
			return err
		}
		var record uploadCheckpoint
		if err := json.Unmarshal(line, &record); err != nil {
			return errors.New("invalid checkpoint in saved upload queue")
		}
		if len(record.AlbumPaths) > 0 && record.Path == "" {
			for _, path := range record.AlbumPaths {
				if q.completed[path] == "" {
					return errors.New("invalid album checkpoint in saved upload queue")
				}
				q.inAlbum[path] = true
			}
		} else if paths[record.Path] && len(record.AlbumPaths) == 0 {
			q.completed[record.Path] = record.MediaKey
		} else {
			return errors.New("invalid checkpoint in saved upload queue")
		}
		position += int64(len(line))
	}
}

func (q *uploadQueue) pending() []UploadWorkItem {
	var pending []UploadWorkItem
	for _, item := range q.header.Items {
		if _, ok := q.completed[uploadWorkPrimaryPath(item)]; !ok {
			pending = append(pending, item)
		}
	}
	return pending
}

func (q *uploadQueue) checkpoint(result FileUploadResult) error {
	if err := q.appendCheckpoint(uploadCheckpoint{Path: result.Path, MediaKey: result.MediaKey}); err != nil {
		return err
	}
	q.completed[result.Path] = result.MediaKey
	return nil
}

func (q *uploadQueue) appendCheckpoint(record uploadCheckpoint) error {
	if err := json.NewEncoder(q.file).Encode(record); err != nil {
		return err
	}
	return q.file.Sync()
}

func (q *uploadQueue) pendingAlbumUploads() map[string]string {
	keys := make(map[string]string)
	for path, key := range q.completed {
		if key != "" && !q.inAlbum[path] {
			keys[path] = key
		}
	}
	return keys
}

func (q *uploadQueue) checkpointAlbum(paths []string) error {
	if err := q.appendCheckpoint(uploadCheckpoint{AlbumPaths: paths}); err != nil {
		return err
	}
	for _, path := range paths {
		q.inAlbum[path] = true
	}
	return nil
}

func (q *uploadQueue) remove() error {
	if q.file != nil {
		if err := q.file.Close(); err != nil {
			return err
		}
		q.file = nil
	}
	return os.Remove(q.path)
}

func (m *UploadManager) finishSavedBatch(queue *uploadQueue, opts UploadOptions) {
	if opts.AlbumName != "" || opts.AlbumAutoMode {
		keys := queue.pendingAlbumUploads()
		if len(keys) > 0 {
			m.handleAlbumCreation(keys, opts.AlbumName, opts.AlbumAutoMode, func(paths []string) {
				if err := queue.checkpointAlbum(paths); err != nil {
					m.reporter.Warning(PreflightWarning{Code: "upload-queue", Message: fmt.Sprintf("Could not save album progress: %v", err)})
					m.Cancel()
				}
			})
			if len(queue.pendingAlbumUploads()) > 0 {
				return
			}
		}
	}
	if !m.isCancelled() && len(queue.pending()) == 0 {
		if err := queue.remove(); err != nil {
			m.reporter.Warning(PreflightWarning{Code: "upload-queue", Message: fmt.Sprintf("Could not remove the completed queue: %v", err)})
		}
	}
}

// EnableSavedUploads is called once by the GUI before accepting any batches.
func (m *UploadManager) EnableSavedUploads(path string) {
	m.queuePath = path
}

func (m *UploadManager) ReportSavedUpload() {
	reporter, ok := m.reporter.(interface{ SavedUpload(SavedUploadStatus) })
	if !ok || m.queuePath == "" {
		return
	}
	if _, err := os.Stat(m.queuePath); errors.Is(err, os.ErrNotExist) {
		reporter.SavedUpload(SavedUploadStatus{})
		return
	}
	status := SavedUploadStatus{Available: true}
	queue, err := lockUploadQueue(m.queuePath)
	if err == nil {
		defer queue.close()
		err = queue.load()
		if err == nil {
			status.Pending = len(queue.pending())
		}
	}
	if err != nil {
		status.Error = err.Error()
	}
	reporter.SavedUpload(status)
}

func (m *UploadManager) DiscardSavedUpload() {
	m.mu.Lock()
	if m.running || m.queuePath == "" {
		m.mu.Unlock()
		return
	}
	queue, err := lockUploadQueue(m.queuePath)
	if err == nil {
		err = queue.remove()
		queue.close()
	}
	m.mu.Unlock()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.reporter.Warning(PreflightWarning{Code: "upload-queue", Message: err.Error()})
	}
	m.ReportSavedUpload()
}

func (m *UploadManager) ResumeSavedUpload(current UploadOptions) {
	m.mu.Lock()
	if m.running || m.queuePath == "" {
		m.mu.Unlock()
		return
	}
	queue, err := lockUploadQueue(m.queuePath)
	if err == nil {
		err = queue.load()
	}
	if err != nil {
		if queue != nil {
			queue.close()
		}
		m.mu.Unlock()
		m.reporter.Warning(PreflightWarning{Code: "upload-queue", Message: fmt.Sprintf("Cannot resume upload: %v", err)})
		m.ReportSavedUpload()
		return
	}
	opts := queue.header.Options
	opts.ForceUpload = false
	opts.requireDuplicateCheck = true
	opts.Api.Proxy = current.Api.Proxy
	opts.Threads = max(1, current.Threads)
	m.beginLocked(opts)
	m.mu.Unlock()
	m.reporter.UploadStart(UploadBatchStart{})
	m.uploadWork(queue.pending(), nil, opts, queue)
}
