// Command numbercheck diagnoses glyph coverage using only a region and image.
// The per-image readings are for the local scorer, never the public report.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"

	"selfagent/internal/receipt"
)

func main() {
	metadata := flag.Bool("metadata", false, "include the supported alphabet alongside readings")
	flag.Parse()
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
	var output any = rows
	if *metadata {
		output = map[string]any{"alphabet": receipt.NumberAlphabet, "rows": rows}
	}
	if err := json.NewEncoder(os.Stdout).Encode(output); err != nil {
		log.Fatal("could not write evidence")
	}
}
