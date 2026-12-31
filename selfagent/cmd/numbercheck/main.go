// Command numbercheck diagnoses digit coverage using only a region and image.
// The per-image readings are for the local scorer, never the public report.
package main

import (
	"encoding/json"
	"log"
	"os"

	"selfagent/internal/receipt"
)

func main() {
	var batch []struct {
		Image  []byte `json:"image"`
		Box    [4]int `json:"box"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	decoder := json.NewDecoder(os.Stdin)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil || len(batch) == 0 {
		log.Fatal("invalid number regions")
	}
	rows := make([]*receipt.NumberEvidence, len(batch))
	for i, x := range batch {
		rows[i] = receipt.ReadNumber(x.Image, x.Box, x.Width, x.Height)
	}
	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		log.Fatal("could not write evidence")
	}
}
