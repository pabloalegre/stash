package videophash

import "testing"

func TestHasHWAccel(t *testing.T) {
	out := "Hardware acceleration methods:\nvdpau\ncuda\nvaapi\nqsv\n"
	if !hasHWAccel(out, "vaapi") {
		t.Error("vaapi not found")
	}
	if hasHWAccel("Hardware acceleration methods:\nvdpau\n", "vaapi") {
		t.Error("vaapi found in output without it")
	}
	if hasHWAccel("Hardware acceleration methods:\nvaapi_x\n", "vaapi") {
		t.Error("partial name matched")
	}
}
