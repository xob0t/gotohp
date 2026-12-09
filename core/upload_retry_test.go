package core

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type retryRecorder struct {
	NopReporter
	results []FileUploadResult
	pending int
}

func (r *retryRecorder) FileResult(result FileUploadResult) {
	r.results = append(r.results, result)
}

func (r *retryRecorder) RetryAvailable(count int) {
	r.pending = count
}

func TestRetryFailedPreservesWorkItemsAndAccount(t *testing.T) {
	restoreConfigGlobals(t)
	AppConfig = DefaultConfig
	AppConfig.Account.Selected = "different@example.invalid"
	ConfigPath = filepath.Join(t.TempDir(), "gotohp.config")

	reporter := &retryRecorder{}
	manager := NewUploadManager(reporter, nil)
	pair := &LivePhotoPair{PhotoPath: "a.heic", VideoPath: "a.mov"}
	manager.retryItems = []UploadWorkItem{{Kind: UploadWorkLivePhoto, LivePhoto: pair}}
	manager.retryOptions = UploadOptions{Api: ApiOptions{Account: "original@example.invalid"}, ForceUpload: true}

	// With no credentials, the retry must report both paths and keep the
	// failed item queued without making a network request.
	manager.RetryFailed(2)
	if len(reporter.results) != 1 || reporter.pending != 1 || manager.IsRunning() {
		t.Fatalf("unexpected retry outcome: results=%v pending=%d", reporter.results, reporter.pending)
	}
	result := reporter.results[0]
	if !result.IsError || !strings.Contains(result.ErrorMessage, "original@example.invalid") ||
		!reflect.DeepEqual(result.Paths, []string{pair.PhotoPath, pair.VideoPath}) {
		t.Fatalf("retry changed the account or split the work item: %+v", result)
	}
}
