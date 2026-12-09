package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUploadQueueResumesAfterPartialCheckpoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upload.jsonl")
	sent := filepath.Join(dir, "sent.jpg")
	pair := &LivePhotoPair{
		PhotoPath: filepath.Join(dir, "failed.heic"), VideoPath: filepath.Join(dir, "failed.mov"),
	}
	items := []UploadWorkItem{
		{Kind: UploadWorkSingle, Single: &SingleMedia{Path: sent}},
		{Kind: UploadWorkLivePhoto, LivePhoto: pair},
	}

	queue, err := lockUploadQueue(path)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	opts := UploadOptions{Api: ApiOptions{Account: "original@example.invalid", Proxy: "http://secret@localhost"}}
	if err := queue.create(items, opts); err != nil {
		t.Fatal(err)
	}
	if other, err := lockUploadQueue(path); err == nil {
		other.close()
		t.Fatal("two processes could take the same queue")
	}
	if err := queue.checkpoint(FileUploadResult{Path: sent, MediaKey: "already-sent"}); err != nil {
		t.Fatal(err)
	}
	if err := queue.checkpointAlbum([]string{sent}); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.file.WriteString(`{"Path":`); err != nil {
		t.Fatal(err)
	}
	queue.close()

	queue, err = lockUploadQueue(path)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.load(); err != nil {
		t.Fatal(err)
	}
	pending := queue.pending()
	if len(pending) != 1 || !slices.Equal(uploadWorkPaths(pending[0]), []string{pair.PhotoPath, pair.VideoPath}) {
		t.Fatalf("unexpected recovery queue: %+v", pending)
	}
	if queue.completed[sent] != "already-sent" || queue.header.Options.Api.Account != opts.Api.Account {
		t.Fatal("checkpoint or original account lost")
	}
	if len(queue.pendingAlbumUploads()) != 0 {
		t.Fatal("an album group already confirmed on disk would be replayed")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret") {
		t.Fatal("proxy credentials were saved")
	}
	if err := queue.checkpoint(FileUploadResult{Path: pair.PhotoPath, MediaKey: "live"}); err != nil {
		t.Fatal(err)
	}
	if len(queue.pending()) != 0 {
		t.Fatal("completed queue retained work items")
	}
	if keys := queue.pendingAlbumUploads(); len(keys) != 1 || keys[pair.PhotoPath] != "live" {
		t.Fatalf("unexpected media awaiting album placement: %v", keys)
	}
}
