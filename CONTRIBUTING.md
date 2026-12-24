# Contributing

Thank you for helping improve Origin Cloud's provider for Terraform and
OpenTofu.

## Issues

Open an issue for anything that is wrong, unclear or missing: an attribute
that behaves differently from its description, a plan that changes when nothing
did, a resource you need. Say which resource or data source it is about, and
include the configuration and the output of `terraform plan` or `apply` where
you can, with tokens and account details removed.

To report a security vulnerability, don't open an issue: use **Report a
vulnerability** on this repository's Security tab, which reaches us privately.

## Pull requests

Pull requests are reviewed and merged here. For anything larger than a small
fix, open an issue first, so that we can agree on the change before you spend
time on it. CI must pass: the checks below, run on every pull request.

## How the provider is built

The resources and data sources (`internal/services/<service><version>`) are
generated from the API definitions in
[origincloudhq/api](https://github.com/origincloudhq/api), at the commit
`API_REVISION` names, by this repository's plugin,
`internal/cmd/protoc-gen-terraform-origincloud`, over the
[Go SDK](https://github.com/origincloudhq/sdk-go)'s packages.
`internal/framework` (the Terraform side of the standard methods) and
`internal/provider` are written by hand. So a change to what a resource
offers starts in the API; a change to how every resource behaves is a change
to the plugin or `internal/framework`.

- A resource message the service can `Get` becomes a **resource** when the
  service can also `Create` and `Delete` it, and a **data source** otherwise.
  A create without a delete fails generation, unless the type is created
  outside Terraform (below). Its name's variables before its own
  (`project`, `zone`) are required attributes that replace it. A resource
  type with several patterns, such as a project's images and the public
  ones, is created in the pattern whose parent its create's HTTP binding
  takes (`{parent=projects/*}`): without such a binding, or with one no
  pattern matches, generation fails. It also gets a data source of the
  same name, which reads one in any pattern by its resource name.
- A resource type **with several parents**, such as a role binding, which is
  an organization's or a project's, is declared in `parents.go`. Each of its
  patterns is `{collection}/{id}/` followed by the same segments, and the
  create has an HTTP binding of each. The resource takes an attribute for
  each parent's id, of which exactly one is set, and changing it replaces the
  resource; an import takes a name of any pattern. The list data source takes
  the same attributes, and sends a second one as the filter of the first's
  list where the list request has a field of its name. A parent attribute
  that was a field in an earlier release is declared too, so that the state
  is upgraded to a name under it. A resource whose parent is such a resource,
  such as a service account's key, takes the same parent attributes, of which
  the one its parent is in is set, and a full name of either pattern as its
  parent.
- A create that takes the id the client chooses (AIP-133), such as
  `CreateProject`'s `project_id`, makes it an attribute that replaces the
  resource: required when the field is `REQUIRED`, optional and computed
  when it is `OPTIONAL`. It is the last segment of the resource's name, which
  is how it is read back and how an import derives it. A deleted resource's
  id can't be used again, so a plan that would replace the resource with the
  id it has, because an immutable top-level attribute changed, or a oneof
  switched away from an immutable member, fails with a message asking for a
  new id. Moving it to another parent doesn't count: its new name is
  another. The guard doesn't see an immutable field nested under a mutable
  one, a replacement forced from the command line (`-replace`), or one of a
  tainted resource: Terraform decides those, not the provider.
- A **singleton**, a resource its parent has one of, such as a project's
  quota (`projects/{project}/quota`), that the service gets and updates but
  doesn't create or delete, is a resource too. Creating it updates it, with
  the fields the configuration sets. Terraform owns a field once it has sent
  it, recorded in the resource's private state after the API accepted it,
  so a failed update changes nothing it owns. A field it owns that the
  configuration no longer sets is unset, planned unknown, as the API may
  answer with no value or fall back to a default, which the state then
  keeps; destroying the resource unsets the fields it owns and leaves the
  others. A field set to the value the API already has, as after an import,
  isn't sent, so it isn't owned until a change sends it. `REQUIRED` fields
  are sent but never owned or unset. Its `OPTIONAL` fields need explicit
  presence, so that one left out keeps its value. A repeated or map field
  can't have it, but is optional and computed the same way, unset meaning
  empty: set to `[]` or `{}`, it is sent empty, and so is one it owns that
  the configuration no longer sets. A singleton with a create fails
  generation. A singleton the service doesn't update is a data source.
- A resource's `id` is its full resource name (AIP-122),
  `//{service}.origincloudapis.eu/{relative name}`, built from the `name` the
  API answers with, which stays the relative name; a data source has one too.
  An imported name must have the resource's pattern, given in either form:
  the full name must be on the resource's own service.
- A field referring to another resource (`google.api.resource_reference`) is
  a string the API checks, and takes a full name: the plan refuses a relative
  one, so that a configuration written before can't replace a resource whose
  reference the API now answers in full. A reference that may take several
  patterns needs nothing of its own.
- A resource whose parent is another resource of its service, such as a
  security group's rule, has an attribute named after its last parent
  variable (`security_group`), which takes the parent's `id`, its full
  name: the other variables are the place both are in (`project`,
  `region`), attributes of their own that must be the parent's, which the
  plan checks. The request takes the parent's relative name, and the state
  holds the full one. A resource whose parent is only a place, such as a
  project, and a singleton, whose parent is its place, take a bare id. The
  list data source takes the parent the same way, and `-` for its last
  segment, to list across parents.
- The state's schema has a version, `framework.StateVersion`, and a
  permanent upgrade from every earlier one, in `internal/framework/names.go`:
  version 0 held the relative name as `id` and a `urn`, and the references
  relative. It rewrites the `id`, and the references of the types the API
  names, to full names, and drops what the schema no longer has. Version 1
  held a child's parent as a bare id, which version 2 holds as the parent's
  full name, derived from the child's own name. Version 2 held the members
  of a oneof that were plain fields then, such as a security group rule's
  peers, as their zero values when unset; version 3 holds them null, as a
  read answers now, so that the first plan after the upgrade replaces
  nothing. A change of
  a resource's state that needs its own upgrade raises the version and keeps
  this one. `testdata/v0.18.0` holds a state a release wrote, which the
  tests upgrade and plan.
- A resource type the service also lists (`List<plural>`, AIP-132) gets a
  second data source named after its plural, such as
  `origincloud_pvs_volumes`, that reads every page of the list. The name's
  variables before the resource's own are its required attributes; each
  item has the data source's attributes, all computed, except secrets. A
  `parent` the request marks `OPTIONAL`, as `ListRoles`' is, makes that
  argument optional: left out, the request names none. A
  required field of the list's request, such as the organization projects
  are listed in, is a required attribute, if it is a string, number, boolean
  or enum; its other fields, such as a filter, are left unset. Items in a
  terminal state are left out.
- `REQUIRED` is required, `OUTPUT_ONLY` computed, `IMMUTABLE` replaces the
  resource when it changes. An `OPTIONAL` `IMMUTABLE` field is also computed,
  keeping the value the API chose when it was left out (the default storage
  class); a mutable `OPTIONAL` field left out stays null, except an enum,
  whose unset value can't be configured: it is also computed, so a value
  left out is the API's (a key's `state`, `ENABLED` for a new one), null
  while the API has chosen none, and removing it from the configuration
  keeps the current value.
- An `INPUT_ONLY` field, such as a grant's `ttl`, is one the API takes but
  never answers with: the state keeps the value the plan set, and no read
  replaces it. It isn't computed. An imported resource has none, so the
  first plan after an import shows it as a change, which replaces the
  resource when the field does.
- Creates, updates and deletes wait on their operation; a create, update or
  delete that answers with the resource, or with nothing, is done when it
  answers. A resource whose create failed after it existed (the operation's
  metadata names it) is kept as tainted. So is a resource with a secret
  whose create was sent again with its request id after the answer was
  lost: the API refuses the repeat with `CONFLICT`, naming the resource in
  the error's metadata, as only the first answer carries the secret. Only
  where the API chose its name: a `CONFLICT` naming one whose id the client
  chooses may be about someone else's.
- A resource not found, or whose `state` is a terminal value, `DELETED` or
  `TERMINATED`, is gone: it leaves the state at a refresh, isn't deleted
  again, and a delete that fails while it goes there succeeds.
- Fields of these kinds are supported, settable or computed:
  - strings, integers, booleans and enums; a settable enum takes its
    values' names only;
  - nested messages, as nested attributes (`SingleNestedAttribute`). Their
    fields follow the same field behaviours, except that a nested message has
    no identifier;
  - repeated fields of those, as lists, or as sets when the field is
    `UNORDERED_LIST` (the API doesn't keep its order): `ListAttribute` and
    `SetAttribute` of scalars, `ListNestedAttribute` and `SetNestedAttribute`
    of messages. A list is compared in order, so a reordered list is a
    change; a set isn't;
  - maps of strings to strings, or to messages (`MapNestedAttribute`).
- A top-level `OPTIONAL` string `etag` (AIP-154) is computed: the API
  chooses it at every change, so it isn't configured or sent, and an update
  doesn't check it.
- A nested message or a repeated field is sent whole. An update names, in its
  mask, the top-level field holding it when anything it sends changed;
  output-only fields within it don't count.
- `IMMUTABLE` on a field holding nested messages replaces the resource when
  what it sends changes, so its output-only fields don't. `IMMUTABLE` inside
  a nested message replaces the resource when that field changes, and an
  `OPTIONAL` `IMMUTABLE` one keeps the value the API chose; when the object
  holding it is new, the value is unknown until the API answers.
- An object the API chooses when it is left out (`IMMUTABLE`, not `REQUIRED`)
  has only optional and computed fields in the schema: left out, Terraform
  plans each field from the configuration unless it is computed, so a
  required one would plan a change at every run. The API checks them.
- An optional attribute left out stays null when the API answers with
  nothing, and one set to `[]` or `{}` stays as it was set. A computed list,
  set or map is empty, not null; a computed object the API leaves out or
  answers with all its fields zero is null. A null element is refused, in
  maps of strings too.
- Any other field fails generation with its name and the reason, so a new
  API that uses one extends the plugin first:
  - other scalars, such as `repeated double fields aren't supported yet`;
  - maps keyed by anything but strings (`only maps keyed by strings are
    supported`), or of strings to other values (`maps of strings to int32
    aren't supported yet, only to strings and messages`);
  - another package's message (`google.longrunning.Operation is another
    package's message, which isn't supported yet`), a google.protobuf
    message other than those below (`google.protobuf.FieldMask fields aren't
    supported yet, of google.protobuf only Timestamp, Duration, Struct, Value
    and ListValue`), a repeated or mapped one of those (`repeated
    google.protobuf.Timestamp fields aren't supported yet`), and a settable
    field of a message holding itself (`… holds itself, which a Terraform
    schema can't describe: …`);
  - in the elements of a settable `UNORDERED_LIST` field, an `OUTPUT_ONLY`
    field (`a field of an UNORDERED_LIST element can't be OUTPUT_ONLY`): the
    element the API answered with would differ from the one set, and a set
    has no order to match them up by;
  - in the elements of a settable repeated or map field, at any depth, an
    `IMMUTABLE` field (`a field of a repeated or map field's elements can't be
    IMMUTABLE: an element has no identity to keep its value for, or to
    replace the resource on`): elements are matched by position or key, so a
    kept value could be planned for another element, and adding or
    reordering elements would replace the resource. The elements of an
    immutable list or map may have one, since any change to them replaces
    the resource anyway; a set's never, as an element whose value the API
    chose would differ from the one set;
  - `UNORDERED_LIST` on a field that isn't repeated, and an `IDENTIFIER` in a
    nested message.
- A `google.type.Date` is a string such as `2026-11-01`.
- A `google.protobuf.Timestamp` is a string in RFC 3339, such as
  `2026-11-01T12:00:00Z`, and a `google.protobuf.Duration` a string in
  seconds, such as `90s`: their JSON forms. Unset is null, a settable one is
  validated, and a value written differently, in another time zone, is kept
  while it is the same instant or length. An update names it, and an
  immutable one replaces the resource, only when the instant or length
  changes.
- A `google.protobuf.Struct`, `Value` or `ListValue` has no fixed type, so it
  is a string of its JSON: `jsonencode` writes it and `jsondecode` reads it.
  A struct is an object, a list value an array, and a value any of them or a
  scalar. Unset is null, and a value set to JSON's null is the string `null`.
  The provider writes it compact, with sorted keys; a configured value is kept
  while it is the same JSON, however it is spaced or ordered. A settable one
  is validated, and an update names it, and an immutable one replaces the
  resource, only when the value changes. Numbers are doubles, so an integer
  beyond 2^53 is rounded.
- A Terraform schema can't describe a message that holds itself, such as a
  type whose list type holds its element's type. An output-only field closing
  such a cycle (its message is already among those holding it) is a string of
  its JSON, which `jsondecode` reads; everything above it stays typed. A
  repeated field's is one array, and a map's one object. It is protojson's
  form with the proto field names, as the attributes are named, compact and
  with sorted keys: enums are names, and unset fields and default values are
  left out. The elements of an `UNORDERED_LIST` field are sorted by their
  JSON. An unset message is null.
- A field with explicit presence (proto3 `optional`) that is `OPTIONAL` is
  optional and computed: left out, the API chooses it, and it can still be
  changed; removing it from the configuration keeps the current value
  rather than clearing it. Unset is null. A message field marked `optional`
  is an object the API may choose, the same way. Neither may be in a list's
  elements, which are matched by position, unless the list is immutable (`a
  field with explicit presence (proto3 optional) can't be in a list's
  elements`); a set's and a map's elements may have them.
- A oneof's members are attributes of their own, of which at most one may be
  set; exactly one when its members are `REQUIRED`. A member that isn't the
  one the oneof holds is null. A member the state keeps, such as an
  immutable one the API chose, is planned null while the configuration
  sets another, so that the other is sent. Switching away from an
  `IMMUTABLE` member, or to one, replaces the resource; switching between
  mutable members updates it, naming both in the mask.
- A boolean that a pair of custom methods sets and clears, rather than an
  update, is a **toggle**, such as a snapshot's `protected`
  (`ProtectSnapshot`, `UnprotectSnapshot`), or a secret version's `enabled`
  (`EnableSecretVersion`, `DisableSecretVersion`). Nothing in the API marks
  such a pair, so each is declared in the plugin's `toggles.go`, which
  generation checks against the API. The methods answer with operations,
  which are waited on, or with the resource itself.
- An output-only string the API answers with only in the create's response,
  such as a generated private key, is a **secret**: sensitive, and kept from
  the create on, though the API never answers with it again. Nothing in the
  API marks such a field either, so each is declared in `secrets.go`, which
  generation checks against the API. A secret of a package the API doesn't
  have yet waits for it, so that it is declared before its service is
  published, and the service's first regeneration has it from the start.
  An imported resource has none, and
  data sources leave it out: no read answers with it.
- A required, immutable string the API answers in a form of its own, such
  as a hosted zone's `dns_name` (`Example.COM` is answered as `example.com`),
  is **spelled**: the state keeps the value configured while the API's answer
  names the same thing, as the framework's `Spelling` for it says, and
  records the answer in the resource's private state, so that a
  configuration changed to it doesn't replace the resource either; only a
  value that names something else does. Nothing in the API marks such a
  field, so each is declared in `spellings.go`, which generation checks
  against the API, as it does secrets.
- A mutable `OPTIONAL` string the API chooses when it is left out, such as a
  node pool's `kubernetes_version`, the cluster's, is a **chosen value**: it
  is optional and computed, and left out it keeps what the API chose. Nothing
  in the API marks such a field, so each is declared in `chosen.go`, which
  generation checks against the API, as it does secrets.
- An update that answers with the resource while the change is still under
  way, such as a cluster's Kubernetes upgrade, which leaves it `UPDATING`, is
  **waited for**: the provider reads the resource until it leaves that state,
  for up to an hour, and fails the apply unless it ends in the expected one,
  with the reason the resource gives. Nothing in the API marks such a
  resource, so each is declared in `waits.go`, which generation checks
  against the API, as it does secrets.
- A field the API sets itself while the resource holds a member of a
  oneof, whatever the request says, such as a record set's `ttl` when it
  aliases a load balancer (60 seconds), has a **fixed value**: the state
  keeps the value the plan or the state holds while the resource holds that
  member, and an update that leaves the member sends it again. Nothing in
  the API marks such a field, so each is declared in `fixed.go`, which
  generation checks against the API, as it does secrets.
- A resource type the API creates but never deletes, such as a support
  case, which is closed instead, is **created outside Terraform**: as a
  resource, Terraform could create it but never destroy it, so its create
  is ignored, and it is a data source, with its plural's when the service
  lists it. Nothing in the API marks such a type, so each is declared in
  `outside.go`, with the reason, which generation checks against the API,
  as it does secrets: one the API doesn't create, or deletes, fails it.
- A resource type whose create answers with a credential to the API, such
  as a service account key's private key (its `credentials_file`), is a
  **credential type**: as a resource, the credential would land in the
  state, where anyone who can read it could act as the account. So
  Terraform never creates, changes or deletes one; it is a data source,
  with its plural's when the service lists it, and the credential's field
  is in no schema. A key is created with the CLI or the console and handed
  over. Nothing in the API marks such a type, so each is declared in
  `credentials.go`, with its field and the reason, which generation checks
  against the API, as it does secrets: one the API doesn't create, or
  whose field isn't an output-only string, fails it. A test over the
  provider's schema (`TestNoResourceOrDataSourceReturnsAPrivateKey`) fails
  on any attribute that could hold a private key, or any sensitive one not
  listed in it.
- A custom method that replaces a resource's key material in place and
  answers with the new material, such as a VPN connection's key
  (`RotateVpnConnectionKey`), is a **rotation**: the resource gets a map of
  strings, `rotation_triggers`, that works like the random provider's
  `keepers`. When the map changes, the update calls the method, waits on its
  operation, and takes the secret it answers with (a secret, above) from
  the answer; the attributes the method renews are planned unknown, and the
  resource isn't replaced. A map set for the first time, as on an imported
  resource, rotates the key too; taking it away, or leaving it out, rotates
  nothing. A rotation that fails after the update leaves the triggers as
  they were, so that the next apply tries it again. The API never answers
  with the map, and a data source has none. Nothing in the API marks such a
  method, so each is declared in `rotations.go`, with the fields it renews,
  which generation checks against the API, as it does toggles; the method
  needs no entry in `methods.go`.
- A boolean argument that only the destruction of a resource uses, such as
  a secret's `force_delete`, is a **delete option**: it sets a boolean field
  of the delete's request (`DeleteSecretRequest.force`, which skips the
  recovery window and frees the id). It is an optional argument that isn't a
  field of the resource, so the API never answers with it: the state keeps the
  configured value, an imported resource has none, and the delete reads it
  from the state, so a change to it has to be applied before the apply that
  destroys the resource. Changing it updates nothing in the API. Nothing in
  the API marks such a field, so each is declared in `deletes.go`, which
  generation checks against the API, as it does toggles. An option that frees
  the id also lifts the refusal of a plan that replaces the resource under
  the id it has, when the option is set in the state. A secret deleted
  without it stays in its recovery window with its id taken, and creating a
  secret with that id is refused by the API with `CONFLICT`, which the
  provider passes on: it doesn't call `RestoreSecret`, which would bring the
  old versions back with the secret.
- A resource type that custom methods (AIP-136) add to its parent and
  destroy, instead of a standard create and delete, such as a secret's
  version (`AddSecretVersion`, `DestroySecretVersion`), is an **addition**,
  declared in `additions.go` with the two methods, which generation checks
  against the API: they must answer with the resource or an operation on it,
  the add must take the `parent`, the destroy the `name`, and the service
  must have no standard create, update or delete for it. The add is the
  resource's create and the destroy its delete, and the API chooses the name,
  so there is no argument for the id, and a change that replaces the
  resource adds one with another name. The last segment of the name, when the
  declaration says it is a number, is a computed attribute (the version's
  `version`). The type also gets a data source of the same name, which reads
  one by its name, in any form the API takes, such as `.../versions/latest`.
- An argument of an addition that is a field of the add's request, not of the
  resource, which the API never returns, is an **input**, declared with the
  addition. A field of bytes, or of a message holding one (`payload.data`),
  is a string, sent as its UTF-8 bytes. Each input is three arguments: one
  kept in the state, sensitive, which replaces the resource when it changes
  (`payload`); a **write-only** one beside it (`payload_wo`), and a version
  that replaces the resource when it changes (`payload_wo_version`), as
  Terraform can't compare a write-only value. Exactly one of the first two is
  set. A write-only argument (Terraform 1.11 and later) is in the
  configuration alone, never in the plan or the state: the create reads it
  from the configuration (`framework.WriteOnly` copies it into the model the
  create is given) and the state is written without it. An imported resource
  has none of the three, so the first plan after an import shows them as a
  change, which replaces the resource.
- A method that reads a resource's secret value, which the plain Get never
  answers with, such as a secret version's payload (`AccessSecretVersion`), is
  an **access**, declared in `accesses.go` with the bytes field of its answer
  (`payload.data`) and the attribute (`payload`), which generation checks
  against the API: the service must have the method, taking a `name` and
  answering with the resource's value, not an operation, and the resource a
  Get. Only the data source that reads the resource by its name has it: the
  Get, then the access with the name the Get answered with, so that `latest`
  is one version for both. The attribute is computed and sensitive, text (the
  bytes as UTF-8), and, as the state keeps it, documented so. A name of the
  resource's parent alone, such as the secret's, reads its `latest`. No
  resource or list has it. A test over the provider's schema
  (`TestNoResourceOrDataSourceReturnsAPrivateKey`) fails on a sensitive
  attribute that isn't listed in it, so the value is added there with the data
  source's name.
- A resource that keeps a history of one field, such as a launch template's
  recipe (AIP-162), is a **revision**: the field is `REQUIRED` and
  `IMMUTABLE`, which would replace the resource when it changes, so each is
  declared in `revisions.go`, with the method that adds a revision, the one
  that lists them, and the field that points at one of them (a template's
  default version), which generation checks against the API. A change to the
  revised field then adds a revision, and the resource is read at its newest
  (`@latest`): the state holds the resource's own name, without the
  `@{version}` the API names a revision with. The field that points at a
  revision is optional and computed, and left out of the configuration it
  is the new revision after every such change, and what it was otherwise.
  The resource also gets a data source of its own name, which reads it
  at any revision by its `name`, and one that lists the revisions
  (`origincloud_compute_launch_template_versions`).
- A resource that is created from a recipe as well as from its own
  arguments, such as an instance launched from a launch template, is a
  **launch**, declared in `launches.go`: the resource's output-only field
  that names the recipe becomes an argument, which makes the create a call
  of the launching method, with the arguments set in the configuration as
  the recipe's overrides (the package's hand-written function maps them).
  Written as `.../web`, `.../web@default` or `.../web@latest`, it is answered
  with the version it resolved to; the state keeps what was written while
  it names the same template, and a number differing from the answered one
  replaces the resource. The arguments the API requires are required only
  without a recipe, and the ones it chooses keep what it answers. One of the
  former that the API makes optional, such as an instance's `key_pair`, is
  optional and keeps what the API answers, when the declaration says what
  leaving it out without a recipe means; any other fails generation.
- A bytes field of a launch's recipe that no answer returns, such as an
  instance's user data, and that methods of its own read and change on the
  resource, is a **user input**, declared in `userdata.go`: the resource gets
  the two attributes of a bytes field (`user_data`, `user_data_base64`), sent
  in the recipe, so an instance that sets one is launched from its recipe
  (`LaunchInstance`), the template's included. A change replaces the
  resource, unless its `state` is the one the API allows the change in
  (`STOPPED`): then the change method sets it in place and the provider waits
  for it. The read method needs a permission of its own, so it is called only
  when the resource is imported, the one time the state doesn't hold the
  value: a caller without the permission imports it unset. The value is
  never logged.
- Every method of a service is called by a generated resource or data
  source, or is **not managed**, such as a query over a window of time
  series, whose answer would change at every plan. Each method not managed
  is declared in `methods.go`, with the reason. A method neither called nor
  declared fails generation, so a method the API adds is never left out
  unnoticed. A declaration the API doesn't have, or that something calls,
  fails it too.

The plugin's tests include a test API, `internal/testapi/firewalls.prototext`,
with a firewall, whose fields are nested messages, lists, sets and maps;
a key, created synchronously, with timestamps, durations, JSON values, fields with
explicit presence, oneofs, a toggle, a secret and a terminal state; and a
vault, whose id the client chooses, with a singleton quota, whose fields
have presence or are repeated, and tickets, created outside Terraform. The
tests check that its generated code in `internal/testapi` is current, and run
Terraform against a fake of it. After changing the plugin or the test API,
generate that code again:

```sh
go test ./internal/cmd/protoc-gen-terraform-origincloud -run TestTestAPI -update
```

The registry docs in `docs/` are generated by tfplugindocs from the schema,
`examples/` and the provider page's template, `templates/index.md.tmpl`. Edit
those or the API's descriptions, never `docs/`.

The regeneration workflow (`.github/workflows/regenerate.yml`) moves the
provider to the newest API and Go SDK release when the SDK releases, and
daily, and opens a pull request when that changes anything, with the next
version. Once its CI passes, it is merged and released without anyone's
hands, unless someone added commits to it, or it adds a service, which needs tests
against a fake of it and its rows in README.md's table first: these wait for
review ([RELEASING.md](RELEASING.md)).

## Checks

Go and network access are all you need; the tools run through `go run`, and
the tests download Terraform (`TF_ACC_TERRAFORM_VERSION`, or the one on the
`PATH`).

```sh
scripts/generate.sh --write   # generate the code and docs again; without --write, check them
scripts/update.sh             # move to the newest API and SDK, and generate
go test ./...                 # runs Terraform against fakes of each service and the test API
ORIGINCLOUD_LIVE_ZONE=projects/<project>/zones/<zone> \
  go test -count=1 -v -run TestLive ./internal/provider   # against the live API
```

The live tests only read, except `TestLivePVS`, which creates and destroys
volumes and snapshots in the zone's project, and `TestLiveDNS`, which
creates and destroys hosted zones, a record set, a VPC and a private zone's
attachment to it. Their credentials need
`roles/owner` on that project, and `roles/viewer` and `roles/billing.viewer`
on its organization, to list its projects, billing accounts and support cases.

CI also checks formatting (`gofmt`), `go mod tidy`, `go vet`, the release
build and the scripts. Releases are described in [RELEASING.md](RELEASING.md).

## License

By contributing, you agree that your contribution is licensed under the
Mozilla Public License 2.0, like the rest of this repository.
