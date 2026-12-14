package access

import (
	"fmt"
	"testing"

	"hitkeep/api"
	"hitkeep/testutil/testdb"
)

func BenchmarkDashboardPermissions(b *testing.B) {
	store := testdb.Shared(b)
	ctx := b.Context()
	user, err := store.CreateUser(ctx, "permissions@example.test", "hash")
	if err != nil {
		b.Fatal(err)
	}
	sites := make([]api.Site, 100)
	for i := range sites {
		site, err := store.CreateSite(ctx, user, fmt.Sprintf("access-%d.example.test", i))
		if err != nil {
			b.Fatal(err)
		}
		sites[i] = *site
	}
	builder := Builder{Store: store}
	for _, n := range []int{1, 100} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				result, err := builder.ForUserSites(ctx, user, sites[:n])
				if err != nil || len(result.Permissions) != n {
					b.Fatalf("got %d roles, want %d: %v", len(result.Permissions), n, err)
				}
			}
		})
	}
}
