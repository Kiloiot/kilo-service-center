package adapters

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
)

// downlinkPreparationTxHandle is the transaction surface a command preparation opens.
type downlinkPreparationTxHandle interface {
	DownlinkPreparation() *postgres.DownlinkPreparation
	Commit() error
	Rollback() error
}

// DownlinkPreparationOps are the operations of one command preparation; the transaction ends outside the caller's hands.
type DownlinkPreparationOps struct {
	*postgres.DownlinkPreparation
}

// DownlinkPreparationTransactionAdapter owns the transaction lifecycle of a command preparation.
type DownlinkPreparationTransactionAdapter struct {
	db *postgres.DB
}

// NewDownlinkPreparationTransactionAdapter creates the adapter over the store.
func NewDownlinkPreparationTransactionAdapter(db *postgres.DB) *DownlinkPreparationTransactionAdapter {
	return &DownlinkPreparationTransactionAdapter{db: db}
}

// Run executes fn inside a transaction; see runInTx.
func (a *DownlinkPreparationTransactionAdapter) Run(ctx context.Context, fn func(DownlinkPreparationOps) error) error {
	begin := func(ctx context.Context) (downlinkPreparationTxHandle, error) { return a.db.BeginTx(ctx) }
	return runInTx(ctx, begin, func(h downlinkPreparationTxHandle) error {
		return fn(DownlinkPreparationOps{h.DownlinkPreparation()})
	})
}
