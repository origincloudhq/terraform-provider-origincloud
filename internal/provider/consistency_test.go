package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"go.origincloud.eu/sdk/core"
)

// A sent is a call and the consistency token it presented.
type sent struct{ method, path, token string }

// tokens is a transport that answers every mutation with a token of its
// own, "after METHOD path", and every read with none, and records what each
// call presented. While meet is above zero, it holds each PATCH until that
// many are under way, so that they are concurrent.
type tokens struct {
	mu    sync.Mutex
	calls []sent
	meet  int
	met   chan struct{}
}

func (tr *tokens) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	tr.calls = append(tr.calls, sent{r.Method, r.URL.Path, r.Header.Get(core.ConsistencyTokenHeader)})
	var wait chan struct{}
	if r.Method == http.MethodPatch && tr.meet > 0 {
		wait = tr.met
		if tr.meet--; tr.meet == 0 {
			close(tr.met)
		}
	}
	tr.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-time.After(10 * time.Second):
			return nil, fmt.Errorf("%s %s: the updates weren't concurrent", r.Method, r.URL.Path)
		}
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && r.Method != http.MethodGet {
		resp.Header.Set(core.ConsistencyTokenHeader, "after "+r.Method+" "+r.URL.Path)
	}
	return resp, err
}

// since returns the calls after the first n.
func (tr *tokens) since(n int) []sent {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Clone(tr.calls[n:])
}

// readsPresent checks that there are reads of path among calls, and that
// each presented token.
func readsPresent(calls []sent, path, token string) error {
	reads := 0
	for _, c := range calls {
		if c.method != http.MethodGet || c.path != path {
			continue
		}
		reads++
		if c.token != token {
			return fmt.Errorf("a read of %s presented %q, not %q", path, c.token, token)
		}
	}
	if reads == 0 {
		return fmt.Errorf("no read of %s in %v", path, calls)
	}
	return nil
}

func TestEachResourceReadsItsOwnWritesInALaterRun(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeDNS(t)
	tr := &tokens{met: make(chan struct{})}
	factories := map[string]func() (tfprotov6.ProviderServer, error){
		"origincloud": providerserver.NewProtocol6WithError(&originCloud{version: "test", httpClient: &http.Client{Transport: tr}}),
	}
	config := func(ttl, more string) string {
		record := func(name string) string {
			return fmt.Sprintf(`
resource "origincloud_dns_record_set" %[1]q {
  project     = "p-1"
  hosted_zone = origincloud_dns_hosted_zone.public.id
  dns_name    = "%[1]s.example.com"
  type        = "A"
  ttl         = %[2]q
  basic       = { values = ["192.0.2.10"] }
}
`, name, ttl)
		}
		return fmt.Sprintf(`
provider "origincloud" {
  endpoint = %q
}

resource "origincloud_dns_hosted_zone" "public" {
  project    = "p-1"
  dns_name   = "example.com"
  visibility = "PUBLIC"
}
`, fake.URL) + record("www") + record("api") + more
	}
	const lists = `
data "origincloud_dns_hosted_zones" "p1" {
  project = "p-1"
}
`
	var www, api string
	names := func(s *terraform.State) error {
		www = "/v1beta1/" + s.RootModule().Resources["origincloud_dns_record_set.www"].Primary.Attributes["name"]
		api = "/v1beta1/" + s.RootModule().Resources["origincloud_dns_record_set.api"].Primary.Attributes["name"]
		return nil
	}
	var before int

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: config("60s", ""), Check: names},
			// Updated at once: each update presents the token its create
			// earned, and each read after it the token the update earned.
			{
				PreConfig: func() {
					tr.mu.Lock()
					defer tr.mu.Unlock()
					before, tr.meet = len(tr.calls), 2
				},
				Config: config("120s", ""),
				Check: func(*terraform.State) error {
					calls := tr.since(before)
					for _, path := range []string{www, api} {
						created := "after POST " + strings.TrimSuffix(path, path[strings.LastIndex(path, "/"):])
						i := slices.IndexFunc(calls, func(c sent) bool { return c.method == http.MethodPatch && c.path == path })
						if i < 0 {
							return fmt.Errorf("no update of %s in %v", path, calls)
						}
						if calls[i].token != created {
							return fmt.Errorf("the update of %s presented %q, not %q", path, calls[i].token, created)
						}
						if err := readsPresent(calls[:i], path, created); err != nil {
							return err
						}
					}
					return nil
				},
			},
			// The reads answered no token, which keeps the stored one; a
			// data source reads without any.
			{
				PreConfig: func() { before = len(tr.since(0)) },
				Config:    config("120s", lists),
				Check: func(*terraform.State) error {
					calls := tr.since(before)
					for _, path := range []string{www, api} {
						if err := readsPresent(calls, path, "after PATCH "+path); err != nil {
							return err
						}
					}
					return readsPresent(calls, "/v1beta1/projects/p-1/hostedZones", "")
				},
			},
		},
	})
}
