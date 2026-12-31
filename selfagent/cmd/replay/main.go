// Command replay checks the pre-review decision from a saved GET /jobs/:id response.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"reflect"

	"selfagent/internal/receipt"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./cmd/replay <job.json>")
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	var job receipt.Job
	if json.Unmarshal(data, &job) != nil || job.State.Rules != receipt.RulesVersion || job.State.OCR == nil || job.State.VLM == nil || job.State.Assessment == nil {
		log.Fatal("expected a compatible snapshot with both extractions and an assessment")
	}
	recorded := job.State.Assessment
	replay := receipt.Job{State: receipt.State{Width: job.State.Width, Height: job.State.Height, OCR: job.State.OCR, VLM: job.State.VLM}}
	replay.Decide()
	if !reflect.DeepEqual(replay.State.Assessment, recorded) {
		log.Fatal("assessment mismatch")
	}
	fmt.Printf("match: %s (%d reasons)\n", replay.Status, len(recorded.Reasons))
}
