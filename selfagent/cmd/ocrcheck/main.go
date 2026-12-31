// Command ocrcheck reports single-reader rule findings without simulating a VLM or a release.
package main

import (
	"encoding/json"
	"log"
	"os"

	"selfagent/internal/receipt"
)

func main() {
	var batch []receipt.Extraction
	if err := json.NewDecoder(os.Stdin).Decode(&batch); err != nil {
		log.Fatal("invalid OCR batch")
	}
	rows := make([][]string, len(batch))
	for i, x := range batch {
		rows[i] = append([]string{}, receipt.RuleIssues(x)...)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"rules": receipt.PairRulesVersion, "issues": rows}); err != nil {
		log.Fatal("could not write checks")
	}
}
