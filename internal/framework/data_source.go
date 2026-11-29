package framework

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"go.origincloud.eu/sdk/core"
	"google.golang.org/protobuf/proto"
)

// A DataSourceSpec maps one API resource type, whose message is P, onto a
// Terraform data source that reads one by its resource name into M. The
// generated code fills it in.
type DataSourceSpec[M any, P proto.Message] struct {
	// TypeName follows the provider's, such as "_pvs_storage_class".
	TypeName string
	Schema   schema.Schema

	// Name returns the resource name the configuration asks for.
	Name      func(*M) string
	FromProto func(P, *M) error
	Get       func(ctx context.Context, client *core.Client, name string) (P, error)
	// Access, when set, reads a secret value the Get doesn't answer with,
	// such as a secret version's payload, into m. It is called after
	// FromProto with the name the Get answered with, so that `latest` is
	// the same version for both.
	Access func(ctx context.Context, client *core.Client, name string, m *M) error
}

// DefaultLatest returns name, or, when it names the resource's parent
// rather than a member of its collection (collection is the segment the
// members are under, such as "/versions/"), the member `latest`.
func DefaultLatest(name, collection string) string {
	if strings.Contains(name, collection) {
		return name
	}
	return strings.TrimSuffix(name, "/") + collection + "latest"
}

// NewDataSource returns the constructor of the data source spec describes.
func NewDataSource[M any, P proto.Message](spec DataSourceSpec[M, P]) func() datasource.DataSource {
	return func() datasource.DataSource { return &DataSource[M, P]{spec: spec} }
}

// A DataSource reads one resource of an API resource type.
type DataSource[M any, P proto.Message] struct {
	spec   DataSourceSpec[M, P]
	client *core.Client
}

var _ datasource.DataSourceWithConfigure = (*DataSource[struct{}, proto.Message])(nil)

func (d *DataSource[M, P]) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + d.spec.TypeName
}

func (d *DataSource[M, P]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = d.spec.Schema
}

func (d *DataSource[M, P]) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if client := configuredClient(req, resp); client != nil {
		d.client = client
	}
}

// configuredClient returns the client the provider configured; nil while
// validating, before the provider is configured, or after an error.
func configuredClient(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) *core.Client {
	if req.ProviderData == nil {
		return nil
	}
	client, ok := req.ProviderData.(*core.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("%T isn't a *core.Client", req.ProviderData))
		return nil
	}
	return client
}

func (d *DataSource[M, P]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m M
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	got, err := d.spec.Get(ctx, d.client, d.spec.Name(&m))
	if err == nil {
		err = d.spec.FromProto(got, &m)
	}
	if err == nil && d.spec.Access != nil {
		err = d.spec.Access(ctx, d.client, d.spec.Name(&m), &m)
	}
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Couldn't read %s%s", providerTypeName, d.spec.TypeName), err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// A ListDataSourceSpec maps one API resource type's List method (AIP-132)
// onto a Terraform data source that reads everything the list returns into
// M. The generated code fills it in.
type ListDataSourceSpec[M any] struct {
	// TypeName follows the provider's, such as "_location_zones".
	TypeName string
	Schema   schema.Schema

	// List sets m's list from the API, every page of it, for the parent
	// m's configuration names, if the list has one.
	List func(ctx context.Context, client *core.Client, m *M) error
}

// NewListDataSource returns the constructor of the data source spec
// describes.
func NewListDataSource[M any](spec ListDataSourceSpec[M]) func() datasource.DataSource {
	return func() datasource.DataSource { return &ListDataSource[M]{spec: spec} }
}

// A ListDataSource reads everything one List method returns.
type ListDataSource[M any] struct {
	spec   ListDataSourceSpec[M]
	client *core.Client
}

var _ datasource.DataSourceWithConfigure = (*ListDataSource[struct{}])(nil)

func (d *ListDataSource[M]) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + d.spec.TypeName
}

func (d *ListDataSource[M]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = d.spec.Schema
}

func (d *ListDataSource[M]) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if client := configuredClient(req, resp); client != nil {
		d.client = client
	}
}

func (d *ListDataSource[M]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m M
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	if err := d.spec.List(ctx, d.client, &m); err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Couldn't list %s%s", providerTypeName, d.spec.TypeName), err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
