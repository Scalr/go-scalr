package client

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// fakePages serves pages of ints. Page n (1-based) holds pages[n-1]; next reports
// whether the server claims another page follows.
type fakePages struct {
	pages     [][]int
	next      func(page int) bool
	fetched   []int
	failAfter int // if > 0, fetching this page returns errFetch
}

var errFetch = errors.New("fetch failed")

func (f *fakePages) fetch(_ context.Context, page int) (*Page[int], error) {
	f.fetched = append(f.fetched, page)
	if f.failAfter > 0 && page == f.failAfter {
		return nil, errFetch
	}
	p := &Page[int]{Pagination: Pagination{CurrentPage: page}}
	if page <= len(f.pages) {
		for _, v := range f.pages[page-1] {
			p.Items = append(p.Items, &v)
		}
	}
	if f.next(page) {
		n := page + 1
		p.Pagination.NextPage = &n
	}
	return p, nil
}

func values(t *testing.T, seq func(func(*int, error) bool)) ([]int, error) {
	t.Helper()
	got := []int{}
	for v, err := range seq {
		if err != nil {
			return got, err
		}
		got = append(got, *v)
	}
	return got, nil
}

func TestPaginate(t *testing.T) {
	ctx := context.Background()

	t.Run("all pages", func(t *testing.T) {
		f := &fakePages{pages: [][]int{{1, 2}, {3, 4}, {5}}, next: func(p int) bool { return p < 3 }}
		got, err := values(t, Paginate(ctx, 1, f.fetch))
		if err != nil {
			t.Fatal(err)
		}
		if want := []int{1, 2, 3, 4, 5}; !slices.Equal(got, want) {
			t.Errorf("items = %v, want %v", got, want)
		}
		if want := []int{1, 2, 3}; !slices.Equal(f.fetched, want) {
			t.Errorf("fetched pages = %v, want %v", f.fetched, want)
		}
	})

	t.Run("starts at the given page", func(t *testing.T) {
		f := &fakePages{pages: [][]int{{1}, {2}, {3}}, next: func(p int) bool { return p < 3 }}
		got, _ := values(t, Paginate(ctx, 2, f.fetch))
		if want := []int{2, 3}; !slices.Equal(got, want) {
			t.Errorf("items = %v, want %v", got, want)
		}
	})

	t.Run("stops on an empty page even if a next page is reported", func(t *testing.T) {
		f := &fakePages{pages: [][]int{{1}}, next: func(int) bool { return true }}
		got, _ := values(t, Paginate(ctx, 1, f.fetch))
		if want := []int{1}; !slices.Equal(got, want) {
			t.Errorf("items = %v, want %v", got, want)
		}
		if want := []int{1, 2}; !slices.Equal(f.fetched, want) {
			t.Errorf("fetched pages = %v, want %v", f.fetched, want)
		}
	})

	t.Run("break stops fetching", func(t *testing.T) {
		f := &fakePages{pages: [][]int{{1, 2}, {3}}, next: func(p int) bool { return p < 2 }}
		for _, err := range Paginate(ctx, 1, f.fetch) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if want := []int{1}; !slices.Equal(f.fetched, want) {
			t.Errorf("fetched pages = %v, want %v", f.fetched, want)
		}
	})

	t.Run("yields the error and stops", func(t *testing.T) {
		f := &fakePages{pages: [][]int{{1}, {2}, {3}}, next: func(int) bool { return true }, failAfter: 2}
		got, err := values(t, Paginate(ctx, 1, f.fetch))
		if !errors.Is(err, errFetch) {
			t.Errorf("err = %v, want %v", err, errFetch)
		}
		if want := []int{1}; !slices.Equal(got, want) {
			t.Errorf("items before the error = %v, want %v", got, want)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		f := &fakePages{next: func(int) bool { return true }}
		_, err := values(t, Paginate(cctx, 1, f.fetch))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
		if len(f.fetched) != 0 {
			t.Errorf("fetched %v after cancellation", f.fetched)
		}
	})
}

func TestCollect(t *testing.T) {
	ctx := context.Background()

	f := &fakePages{pages: [][]int{{1, 2}, {3}}, next: func(p int) bool { return p < 2 }}
	items, err := Collect(Paginate(ctx, 1, f.fetch))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || *items[0] != 1 || *items[2] != 3 {
		t.Errorf("Collect returned %d items", len(items))
	}

	f = &fakePages{pages: [][]int{{1}, {2}}, next: func(int) bool { return true }, failAfter: 2}
	if items, err := Collect(Paginate(ctx, 1, f.fetch)); !errors.Is(err, errFetch) || items != nil {
		t.Errorf("Collect = (%v, %v), want (nil, %v)", items, err, errFetch)
	}
}
