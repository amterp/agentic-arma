package fetch

import "runtime"

// The pins. Sizes and hashes are the releases' own (each release publishes a
// checksum.txt), checked again against GitHub's asset digests when pinned.
const (
	EngineVersion = "2.0.3"
	ModelVersion  = "kokoro-int8-multi-lang-v1_0"
)

var engines = map[string]Asset{
	// The Windows build is the static one, with onnxruntime linked into each
	// program. On Windows 11 with Windows ML, the shared build's program loaded
	// the older onnxruntime.dll Windows ML puts in System32 instead of the one
	// beside it, and crashed on the API version it asked for. The
	// archive's 1.5 GB is mostly libraries and other tools, so only the one
	// program the kokoro backend runs is installed.
	"windows/amd64": {
		Name:      "sherpa-onnx",
		Version:   EngineVersion,
		URL:       "https://github.com/k2-fsa/sherpa-onnx/releases/download/v2.0.3/sherpa-onnx-v2.0.3-win-x64-static-MT-Release.tar.bz2",
		SizeBytes: 259793931,
		SHA256:    "90b1a4b58ef764dcbdc628e89371da49069a964da9fa66857d4a6b3a86c12f2f",
		License:   "Apache-2.0 (sherpa-onnx), MIT (onnxruntime)",
		Keep:      []string{"bin/sherpa-onnx-offline-tts.exe"},
		Probe:     "bin/sherpa-onnx-offline-tts.exe",
	},
	"linux/amd64": {
		Name:      "sherpa-onnx",
		Version:   EngineVersion,
		URL:       "https://github.com/k2-fsa/sherpa-onnx/releases/download/v2.0.3/sherpa-onnx-v2.0.3-linux-x64-shared.tar.bz2",
		SizeBytes: 29936514,
		SHA256:    "615b1bf0140bf09051c15fde6579e48543696352ebd477217d2e69b49d9aec13",
		License:   "Apache-2.0 (sherpa-onnx), MIT (onnxruntime)",
		Probe:     "bin/sherpa-onnx-offline-tts",
	},
}

// Model is the Kokoro voice model, from sherpa-onnx's own model release:
// it packages the tokens, lexicons and voice table sherpa-onnx loads. Its
// espeak-ng-data directory is not installed: sherpa-onnx 2.x does not read it,
// and leaving it out keeps GPL-licensed data out of the install.
var Model = Asset{
	Name:      "kokoro",
	Version:   ModelVersion,
	URL:       "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/kokoro-int8-multi-lang-v1_0.tar.bz2",
	SizeBytes: 132353410,
	SHA256:    "72c347230107ef8a31098ec4d468a605244beef5f1ed00db97efa13518800653",
	License:   "Apache-2.0",
	Skip:      []string{"espeak-ng-data"},
	Probe:     "model.int8.onnx",
}

// Engine returns the engine build for this machine, if there is one.
func Engine() (Asset, bool) {
	asset, ok := engines[runtime.GOOS+"/"+runtime.GOARCH]
	return asset, ok
}
