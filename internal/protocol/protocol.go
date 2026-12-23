// Package protocol contains the wire types shared by the scheduler and node.
package protocol

type Request struct {
	Model          string    `json:"model"` // CustomVoice, VoiceDesign, Base, IndexTTS
	Input          string    `json:"input"`
	Voice          string    `json:"voice"` // speaker name or owner-scoped reference ID
	Language       string    `json:"language"`
	Instructions   string    `json:"instructions"`
	Emotion        []float64 `json:"emotion,omitempty"`
	DurationFactor float64   `json:"duration_factor"`
	PauseMS        int       `json:"pause_ms"`
}
type Claim struct {
	Node   string   `json:"node"`
	Models []string `json:"models"`
}
type Task struct {
	ID         string  `json:"id"`
	Lease      string  `json:"lease"`
	Request    Request `json:"request"`
	Transcript string  `json:"transcript"`
}
type Progress struct {
	Stage string `json:"stage"`
}
type Failure struct {
	Error string `json:"error"`
}
