// Command backuprestore reconstructs a PostgreSQL dump from an OSS snapshot.
package main

import (
	"flag"
	"log"

	"github.com/rpbox/server/internal/backup"
	"github.com/rpbox/server/internal/config"
)

func main() {
	name := flag.String("snapshot", "", "filename from incremental-v1/snapshots/")
	output := flag.String("out", "", "new local dump path")
	flag.Parse()
	if *name == "" || *output == "" {
		log.Fatal("both -snapshot and -out are required")
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if err = backup.RestoreSnapshot(cfg, *name, *output); err != nil {
		log.Fatal(err)
	}
	log.Printf("Verified dump ready for pg_restore: %s", *output)
}
