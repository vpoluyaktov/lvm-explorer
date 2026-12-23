// Package explain is the hook for a future explanation of a problem. Nothing
// implements it yet, and an implementation only ever receives copies of data.
package explain

import (
	"context"

	"github.com/vpoluyaktov/lvm-explorer/internal/model"
)

// Facts is what an explanation is based on.
type Facts struct {
	Node     model.Node
	Problems []model.Problem
}

// Explainer turns facts into prose. It cannot change the system.
type Explainer interface {
	Explain(ctx context.Context, f Facts) (string, error)
}
