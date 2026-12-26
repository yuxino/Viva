// Command export-viva converts a selected WebKit backup to a portable settings file.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/yuxino/Viva/next/internal/migrate"
)

func main() {
	from := flag.String("from", "", "offline folder containing localstorage.sqlite3")
	to := flag.String("out", "", "new path for viva-settings.json")
	flag.Parse()
	if *from == "" || *to == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := export(*from, *to); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Exported Viva settings. This file contains private workspace paths.")
}

func export(source, output string) error {
	data, err := migrate.ExportSettings(source)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(output)
	}
	return err
}
