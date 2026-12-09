# Terraform Provider for the Tenzir Platform

Manage organizations, workspaces, access, secrets, ingest endpoints,
deployments and their configuration files of the
[Tenzir Platform](https://platform.tenzir.com) with Terraform. The provider is
built on the
[Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework).
See the [reference](https://tenzir.com/docs/reference/terraform) for setup
and every resource.

## Upgrading from 0.x

Version 1.0 targets the Tenzir Platform at platform.tenzir.com and shares no
resources with 0.x, which targets the previous platform at app.tenzir.com.
There is no state migration: remove the old resources from your state, then
import or recreate them with the new ones. To stay on the previous platform,
pin `version = "~> 0.1"`.

## Usage

```hcl
terraform {
  required_providers {
    tenzir = {
      source  = "tenzir/tenzir"
      version = "~> 1.0"
    }
  }
}

provider "tenzir" {}

data "tenzir_organization" "acme" {
  slug = "acme"
}

resource "tenzir_workspace" "soc" {
  organization_id = data.tenzir_organization.acme.id
  slug            = "soc"
}
```

The provider reads the platform address from `url` or `TENZIR_PLATFORM_URL`,
defaulting to `https://platform.tenzir.com`, and finds the API through
`/.well-known/tenzir-platform` there. It authenticates with one of:

- `api_key` or `TENZIR_API_KEY`: a user API key (`tnzu_…`). Mint one with
  `tenzir platform api-key create` from the
  [CLI](https://tenzir.com/docs/reference/cli/#manage-the-platform).
- `token` or `TENZIR_TOKEN`: an OIDC bearer token the platform accepts.
- `token_file` or `TENZIR_TOKEN_FILE`: a file that holds such a token, read
  again for every request, so that a job can replace a token that expires
  during an apply.

An API key acts as its user, limited further by its own policy. The user
needs every permission that the managed resources need; each resource's
documentation lists them.

Without `plan`, `tenzir_organization` creates a Community organization with
the provider's authenticated user as its sole owner. It resolves that user
through `GET /account` and needs `User.createOrganization` on that user.

A platform administrator's key may set organizations up for others: create
one on the provisioned plan, which bills nothing, and make its own user the
owner with `tenzir_organization_member` and `tenzir_current_user`. The key's
policy must name those permissions too, `Root.createOrganization` and
`Organization.addMember`.

### Resources

- `tenzir_workspace`
- `tenzir_organization` and `tenzir_organization_member`, the latter for the
  account that manages an organization, not for its users
- `tenzir_demo_organization`, Tenzir-internal: the organization new users join
- `tenzir_role` and `tenzir_role_assignment`
- `tenzir_api_key`
- `tenzir_secret`, at the organization, workspace or deployment level
- `tenzir_ingest_endpoint`
- `tenzir_deployment`, `tenzir_hosted_deployment` and `tenzir_deployment_key`
- `tenzir_configuration_file`, one file of a workspace's configuration branch

### Data sources

- `tenzir_organization` and `tenzir_workspace`
- `tenzir_members` and `tenzir_roles`
- `tenzir_current_user`
- `tenzir_deployment`, `tenzir_deployment_types` and `tenzir_deployment_images`

See [`docs/`](docs/) for every attribute, and [`examples/`](examples/).

## Development

- `main.go`: the provider server.
- `internal/provider/`: the provider, resources and data sources.
- `internal/client/`: a hand-written client for the platform API, one file
  per API group.

```sh
make build test
```

### Local testing with `dev_overrides`

To run a local build, install it into `$GOPATH/bin`:

```sh
make install
```

Then point Terraform at it in `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides {
    "tenzir/tenzir" = "/home/<you>/go/bin"
  }
  direct {}
}
```

With the override, `terraform plan` and `apply` use the local binary without
`terraform init`.

### Acceptance tests

Acceptance tests create, import, update and delete real resources. Run them
against a local platform from `tenzir/mono`:

```sh
cd platform
nix develop .#platform -c tools/bin/dev up -d --no-tui --session tf-provider
```

Sign in at `/auth/login` and mint an API key, for example with the platform
CLI. Then:

```sh
export TENZIR_PLATFORM_URL=http://localhost:3100
export TENZIR_API_KEY=tnzu_...
export TENZIR_TEST_ORGANIZATION=local-dev
make testacc
```

With `TF_ACC` set, `TestContract` also checks every API operation the client
calls against the platform's `openapi.json`. To check a locally generated
OpenAPI document without a running platform:

```sh
TENZIR_OPENAPI_FILE=/path/to/openapi.json go test ./internal/client -run TestContract -v
```

This checks method/path availability; request and behavior tests cover the
semantics those checks cannot detect.

### Documentation

`docs/` is generated from schema descriptions and `examples/`:

```sh
make docs
```

## License

This repository is licensed under the [Apache License, Version 2.0](./LICENSE)
(see also [NOTICE](./NOTICE)).
