package client

import (
	"context"
	"iter"
)

// MaxPageSize is the largest page size the API accepts. List iterators request pages
// of this size unless the options set a smaller one.
const MaxPageSize = 100

// Pagination holds the pagination metadata of a JSON:API listing.
type Pagination struct {
	CurrentPage int  `json:"current-page"`
	PageSize    int  `json:"page-size"`
	PrevPage    *int `json:"prev-page"`
	NextPage    *int `json:"next-page"` // nil on the last page
	TotalPages  int  `json:"total-pages"`
	TotalCount  int  `json:"total-count"`
}

// Page is a single page of a listing, as returned by the generated ...Page methods.
type Page[T any] struct {
	Items      []*T
	Pagination Pagination
}

// HasNext reports whether the server reported a page after this one.
func (p *Page[T]) HasNext() bool {
	return p.Pagination.NextPage != nil
}

// Paginate returns an iterator over the items of consecutive pages, starting at startPage.
// fetch is called lazily for each page. Iteration stops after a page without a next page,
// at an empty page (so a server that keeps reporting a next page can't keep it going), or
// at the first error, which is yielded with a nil item.
func Paginate[T any](
	ctx context.Context,
	startPage int,
	fetch func(ctx context.Context, page int) (*Page[T], error),
) iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		for page := startPage; ; page++ {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			p, err := fetch(ctx, page)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, item := range p.Items {
				if !yield(item, nil) {
					return
				}
			}
			if len(p.Items) == 0 || !p.HasNext() {
				return
			}
		}
	}
}

// Collect gathers all items of a list iterator into a slice. It returns the first error
// instead, if any.
//
//	workspaces, err := client.Collect(c.Workspace.ListWorkspaces(ctx, opts))
func Collect[T any](seq iter.Seq2[T, error]) ([]T, error) {
	items := []T{} // length unknown up front; empty, not nil, for an empty listing
	for item, err := range seq {
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}
