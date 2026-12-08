package core

import "testing"

type stubLivePhotoMetadataReader struct {
	photos map[string]string
	videos map[string]LivePhotoMetadata
}

func (reader stubLivePhotoMetadataReader) PhotoContentIdentifier(path string) (string, error) {
	if identifier, ok := reader.photos[path]; ok {
		return identifier, nil
	}
	return "", ErrContentIdentifierMissing
}

func (reader stubLivePhotoMetadataReader) VideoLivePhotoMetadata(path string) (LivePhotoMetadata, error) {
	if metadata, ok := reader.videos[path]; ok {
		return metadata, nil
	}
	return LivePhotoMetadata{}, ErrContentIdentifierMissing
}

func TestLivePhotoCandidateType(t *testing.T) {
	cases := map[string]string{
		"IMG_0001.HEIC": "photo",
		"IMG_0001.jpg":  "photo",
		"IMG_0001.MOV":  "video",
		"IMG_0001.mov":  "video",
		"IMG_0001.MP4":  "video",
		"IMG_0001.mp4":  "video",
		"IMG_0001.png":  "",
		"IMG_0001.m4v":  "",
	}
	for path, want := range cases {
		if got := livePhotoCandidateType(path); got != want {
			t.Errorf("livePhotoCandidateType(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestClassifyUploadWorkPairsMP4MotionComponent(t *testing.T) {
	const identifier = "0F2B1C3D-4E5F-6071-8293-A4B5C6D7E8F9"
	reader := stubLivePhotoMetadataReader{
		photos: map[string]string{"IMG_0001.HEIC": identifier},
		videos: map[string]LivePhotoMetadata{
			"IMG_0001.MP4": {ContentIdentifier: identifier, HasStillImageTime: true},
		},
	}

	work, warnings := ClassifyUploadWork(
		[]string{"IMG_0001.HEIC", "IMG_0001.MP4", "clip.mp4"},
		LivePhotoClassificationOptions{Enabled: true},
		reader,
	)

	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %+v", warnings)
	}
	if len(work) != 2 {
		t.Fatalf("got %d work items, want 2: %+v", len(work), work)
	}
	if work[0].Kind != UploadWorkLivePhoto || work[0].LivePhoto.PhotoPath != "IMG_0001.HEIC" || work[0].LivePhoto.VideoPath != "IMG_0001.MP4" {
		t.Fatalf("first item is not the HEIC+MP4 Live Photo pair: %+v", work[0])
	}
	if work[1].Kind != UploadWorkSingle || work[1].Single.Path != "clip.mp4" {
		t.Fatalf("plain MP4 without Live Photo metadata should upload as a single file: %+v", work[1])
	}
}

type recordingLivePhotoMetadataReader struct {
	stubLivePhotoMetadataReader
	videoReads []string
}

func (reader *recordingLivePhotoMetadataReader) VideoLivePhotoMetadata(path string) (LivePhotoMetadata, error) {
	reader.videoReads = append(reader.videoReads, path)
	return reader.stubLivePhotoMetadataReader.VideoLivePhotoMetadata(path)
}

func TestClassifyUploadWorkFilenameModeOnlyProbesVideosWithMatchingStill(t *testing.T) {
	reader := &recordingLivePhotoMetadataReader{
		stubLivePhotoMetadataReader: stubLivePhotoMetadataReader{
			videos: map[string]LivePhotoMetadata{
				"IMG_0002.mp4": {HasStillImageTime: true},
			},
		},
	}

	work, warnings := ClassifyUploadWork(
		[]string{"clip.mp4", "IMG_0001.jpg", "IMG_0001.mp4", "IMG_0002.jpg", "IMG_0002.mp4"},
		LivePhotoClassificationOptions{Enabled: true, IgnoreAppleMetadata: true},
		reader,
	)

	if len(reader.videoReads) != 2 || reader.videoReads[0] != "IMG_0001.mp4" || reader.videoReads[1] != "IMG_0002.mp4" {
		t.Fatalf("probed videos %v, want only the two with a same-stem still", reader.videoReads)
	}
	if len(warnings) != 1 || warnings[0].Code != "missing-still-image-time" || warnings[0].Paths[0] != "IMG_0001.mp4" {
		t.Fatalf("want one missing-still-image-time warning for IMG_0001.mp4, got %+v", warnings)
	}
	if warnings[0].Message != "video matches a photo by filename but has no Live Photo still-image-time marker" {
		t.Fatalf("filename-mode warning should not claim a content identifier: %q", warnings[0].Message)
	}

	kinds := make([]string, 0, len(work))
	for _, item := range work {
		if item.Kind == UploadWorkLivePhoto {
			kinds = append(kinds, "live:"+item.LivePhoto.PhotoPath+"+"+item.LivePhoto.VideoPath)
		} else {
			kinds = append(kinds, "single:"+item.Single.Path)
		}
	}
	want := []string{"single:clip.mp4", "single:IMG_0001.jpg", "single:IMG_0001.mp4", "live:IMG_0002.jpg+IMG_0002.mp4"}
	if len(kinds) != len(want) {
		t.Fatalf("work = %v, want %v", kinds, want)
	}
	for index := range want {
		if kinds[index] != want[index] {
			t.Fatalf("work = %v, want %v", kinds, want)
		}
	}
}
