// Command mioty-report reads an export of a KiloCenter database and writes a private report about
// every mioty device. It never connects to a database.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/devicereport"
)

const (
	exitOK         = 0
	exitFailed     = 1
	exitIncomplete = 3

	usageExport  = "path of the export file made with the script printed by -print-export-sql"
	usageOut     = "folder the private report is written to"
	usagePrint   = "print the read-only export script and exit"
	errNeedFiles = "both -export and -out are needed"
	msgWritten   = "Report written to %s (%d devices, %d need an answer first)\n"
	msgFailed    = "mioty-report: %v\n"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr *os.File) int {
	flags := flag.NewFlagSet("mioty-report", flag.ContinueOnError)
	flags.SetOutput(stderr)
	messages := log.New(stderr, "", 0)
	exportPath := flags.String("export", "", usageExport)
	outDir := flags.String("out", "", usageOut)
	printSQL := flags.Bool("print-export-sql", false, usagePrint)
	if err := flags.Parse(args); err != nil {
		return exitFailed
	}
	if *printSQL {
		if _, err := stdout.WriteString(devicereport.ExportScript()); err != nil {
			messages.Printf(msgFailed, err)
			return exitFailed
		}
		return exitOK
	}
	if *exportPath == "" || *outDir == "" {
		messages.Println(errNeedFiles)
		return exitFailed
	}
	report, err := read(*exportPath)
	if err != nil {
		messages.Printf(msgFailed, err)
		return exitCode(err)
	}
	if err := devicereport.WriteReport(*outDir, report); err != nil {
		messages.Printf(msgFailed, err)
		return exitFailed
	}
	log.New(stdout, "", 0).Printf(msgWritten, *outDir, len(report.Devices), report.IncompleteDevice)
	if report.IncompleteDevice > 0 {
		return exitIncomplete
	}
	return exitOK
}

func read(path string) (*devicereport.Report, error) {
	file, err := os.Open(path) // #nosec G304 -- path is the operator's argument
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Printf(msgFailed, err)
		}
	}()
	snapshot, err := devicereport.ReadExport(file)
	if err != nil {
		return nil, err
	}
	return devicereport.Build(context.Background(), snapshot) // context-root: process
}

func exitCode(err error) int {
	if errors.Is(err, devicereport.ErrExportIncomplete) {
		return exitIncomplete
	}
	return exitFailed
}
