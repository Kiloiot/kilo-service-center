package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/interfaces"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
)

const (
	sqlDriverName       = "postgres"
	unknownValue        = "-"
	decodeHistoryHeader = "SOURCE\tORGANIZATION\tSTATUS\tFORMAT\tVERSION KNOWN\tUPLINKS"
	decodeHistoryRowFmt = "%s\t%s\t%s\t%s\t%t\t%d\n"
	tablePadding        = 2
)

var errTenantRequired = errors.New("decode-history requires -tenant with a positive owner tenant ID")

func printDecodeHistory(ctx context.Context, config *postgres.Config, tenantID int64, out io.Writer) (err error) {
	if tenantID <= 0 {
		return errTenantRequired
	}
	log := logger.Get()
	connection := postgres.NewConnectionManager(config, log)
	if err := connection.Connect(ctx); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, connection.Close()) }()

	repository := postgres.NewMessageRepository(sqlx.NewDb(connection.GetDB(), sqlDriverName), clock.SystemClock{}, log)
	return writeDecodeHistory(ctx, repository, tenantID, out)
}

func writeDecodeHistory(ctx context.Context, reader interfaces.DecodeHistoryReader, tenantID int64, out io.Writer) error {
	counts, err := reader.CountDecodeHistory(ctx, tenantID)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(out, 0, 0, tablePadding, ' ', 0)
	if _, err := fmt.Fprintln(table, decodeHistoryHeader); err != nil {
		return err
	}
	for _, count := range counts {
		if _, err := fmt.Fprintf(table, decodeHistoryRowFmt, count.Source, organizationText(count), statusText(count),
			formatText(count), count.HasVersion, count.Count); err != nil {
			return err
		}
	}
	return table.Flush()
}

func organizationText(count models.DecodeHistoryCount) string {
	if count.OrganizationID == nil {
		return unknownValue
	}
	return count.OrganizationID.String()
}

func statusText(count models.DecodeHistoryCount) string {
	if count.Status == "" {
		return unknownValue
	}
	return count.Status
}

func formatText(count models.DecodeHistoryCount) string {
	if count.Format == nil {
		return unknownValue
	}
	return fmt.Sprint(*count.Format)
}
