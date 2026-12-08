package fsutil

import "testing"

func TestIsNASSystemPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/volume1/video/movie.mp4", false},
		{"/volume1/video/@eaDir/movie.mp4/SYNOVIDEO_VIDEO_SCREENSHOT.jpg", true},
		{"/volume1/video/@eaDir", true},
		{"/volume1/video/#recycle/old.mp4", true},
		{"/volume1/video/#snapshot/GMT+01-2026.12.01/a.mp4", true},
		{"/volume1/video/my@eaDir/a.mp4", false},
		{"/share/Multimedia/@Recycle/a.mp4", true},
	}

	for _, tt := range tests {
		if got := IsNASSystemPath(tt.path); got != tt.want {
			t.Errorf("IsNASSystemPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}
