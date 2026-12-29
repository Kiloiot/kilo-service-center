package devicereport

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed export_query.sql
var exportQuery string

// Private file modes: the report names companies and devices.
const (
	privateFileMode os.FileMode = 0o600
	privateDirMode  os.FileMode = 0o700
	textReportName              = "mioty-report.txt"
	jsonReportName              = "mioty-report.json"
	exportBegin                 = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\n"
	exportCommit                = "COMMIT;\n"
	errFmtWrite                 = "write %s: %w"
	errFmtMkdir                 = "create %s: %w"
)

// ExportScript is the read-only script a person runs against the database: one snapshot, counts and
// states only, never key bytes, check values or readings.
func ExportScript() string { return exportBegin + exportQuery + exportCommit }

// WriteReport writes the text and the machine-readable report into dir, readable by their owner only.
func WriteReport(dir string, report *Report) error {
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return fmt.Errorf(errFmtMkdir, dir, err)
	}
	var text bytes.Buffer
	if err := Render(&text, report); err != nil {
		return err
	}
	machine, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := writePrivate(filepath.Join(dir, textReportName), text.Bytes()); err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, jsonReportName), machine)
}

func writePrivate(path string, content []byte) error {
	if err := os.WriteFile(path, content, privateFileMode); err != nil {
		return fmt.Errorf(errFmtWrite, path, err)
	}
	if err := os.Chmod(path, privateFileMode); err != nil {
		return fmt.Errorf(errFmtWrite, path, err)
	}
	return nil
}
