package signals

import (
	"time"

	"bright/internal/transcript"
)

// lastTranscriptAnswer reads the final text of the last turn from a tool's own transcript,
// for tools that do not send it with the event. The file can be a moment behind.
func lastTranscriptAnswer(tool, path string) string {
	for try := 0; ; try++ {
		if text := transcript.LastAnswer(tool, path); text != "" || try == 3 {
			return text
		}
		time.Sleep(150 * time.Millisecond)
	}
}
