// Command dumpcheckpoint decodes a purwabaya billing checkpoint file
// (internal/billing/checkpoint.go's gob-encoded, append-only stream of
// billing.CheckpointEntry) and prints its contents as human-readable
// JSON, so a checkpoint can be inspected/verified offline without a live
// server. The file holds one entry per --checkpoint-interval tick ever
// taken (history, not just the latest) — this prints all of them, oldest
// first.
package main

import (
	"encoding/gob"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"equnix.asia/purwabaya/internal/billing"
)

func main() {
	path := flag.String("path", billing.DefaultCheckpointPath, "checkpoint file to decode")
	flag.Parse()

	f, err := os.Open(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer f.Close()

	dec := gob.NewDecoder(f)
	var entries []billing.CheckpointEntry
	for {
		var entry billing.CheckpointEntry
		if err := dec.Decode(&entry); err != nil {
			if err == io.EOF {
				break
			}
			fmt.Fprintln(os.Stderr, "decode:", err)
			os.Exit(1)
		}
		entries = append(entries, entry)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(entries); err != nil {
		fmt.Fprintln(os.Stderr, "encode:", err)
		os.Exit(1)
	}
}
