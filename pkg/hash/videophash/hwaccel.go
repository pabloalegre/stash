package videophash

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stashapp/stash/pkg/ffmpeg"
	"github.com/stashapp/stash/pkg/logger"
)

// vaapiDevice is the render node used for VAAPI decoding on Intel and AMD
// GPUs, such as the UHD Graphics 600 of a Synology DS220+.
const vaapiDevice = "/dev/dri/renderD128"

// envDisableHWDecode turns hardware decoding of phash screenshots off when
// set to "0" or "false".
const envDisableHWDecode = "STASH_PHASH_HWACCEL"

var (
	hwOnce     sync.Once
	hwArgs     []string
	hwDisabled atomic.Bool
)

// hwInputArgs returns the ffmpeg input arguments that decode the video on
// the GPU, or nil when hardware decoding is not available. Decoding on the
// GPU only changes how frames are decoded, not which frames are taken, so
// the phash stays comparable with the ones on stash-box.
func hwInputArgs(encoder *ffmpeg.FFMpeg) []string {
	hwOnce.Do(func() {
		hwArgs = detectHWDecode(encoder)
	})

	if hwDisabled.Load() {
		return nil
	}
	return hwArgs
}

// disableHWDecode stops using hardware decoding for the rest of the run,
// after it failed on a file.
func disableHWDecode(reason error) {
	if hwDisabled.CompareAndSwap(false, true) {
		logger.Warnf("[generator] hardware decoding for phash failed, using software decoding from now on: %v", reason)
	}
}

func detectHWDecode(encoder *ffmpeg.FFMpeg) []string {
	if v := strings.ToLower(os.Getenv(envDisableHWDecode)); v == "0" || v == "false" {
		logger.Infof("[generator] hardware decoding for phash disabled by %s", envDisableHWDecode)
		return nil
	}

	if encoder == nil || encoder.Path() == "" {
		return nil
	}

	f, err := os.OpenFile(vaapiDevice, os.O_RDWR, 0)
	if err != nil {
		logger.Debugf("[generator] no hardware decoding for phash: cannot open %s: %v", vaapiDevice, err)
		return nil
	}
	f.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, encoder.Path(), "-hide_banner", "-hwaccels").CombinedOutput()
	if err != nil || !hasHWAccel(string(out), "vaapi") {
		logger.Infof("[generator] no hardware decoding for phash: ffmpeg at %s has no VAAPI support", encoder.Path())
		return nil
	}

	logger.Infof("[generator] using VAAPI hardware decoding (%s) for phash screenshots", vaapiDevice)
	return []string{"-hwaccel", "vaapi", "-hwaccel_device", vaapiDevice}
}

// hasHWAccel reports whether the output of ffmpeg -hwaccels lists name.
func hasHWAccel(hwaccelsOutput, name string) bool {
	for _, line := range strings.Split(hwaccelsOutput, "\n") {
		if strings.TrimSpace(line) == name {
			return true
		}
	}
	return false
}
