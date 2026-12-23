// Package engines bundles only the private stdin/stdout model adapters.
// All model weights, third-party code and Python environments stay on the node.
package engines

import _ "embed"

//go:embed qwen.py
var Qwen string

//go:embed index.py
var Index string
