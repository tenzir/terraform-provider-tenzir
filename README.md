# Terraform Provider for the Tenzir Platform

Manage organizations, workspaces, access, secrets, ingest endpoints,
deployments and their configuration files of the
[Tenzir Platform](https://platform.tenzir.com) with Terraform. The provider is
built on the
[Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework).
See the [reference](https://tenzir.com/docs/reference/terraform) for setup
and every resource.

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

### Upgrade notes for 1.1

`tenzir_organization` now recognizes Complimentary Enterprise organizations
on import and refresh. Upgrade the provider first. Existing
`plan = "provisioned"` configurations still refresh without replacement.
You may omit the deprecated argument without changing access or billing.
Do not use it to create an organization: import an existing one by ID or
slug instead. Terraform does not manage Complimentary access.

`tenzir_demo_organization` and `tenzir_organization_member` are deprecated.
Before the platform retires its setup endpoints:

1. Record the existing demo organization and role IDs. Configure those same
   IDs in the platform's Helm values (`installation.demo.organizationId`
   and `installation.demo.roleId`) and verify onboarding. Keep the existing
   owner, role, organization and all their dependent resources.
2. On Terraform 1.7+, replace **only** the deprecated resource declarations
   with the following blocks, substituting your actual resource addresses.
   Remove references and dependencies on the two detached resources.

   ```hcl
   removed {
     from = tenzir_demo_organization.this
     lifecycle {
       destroy = false
     }
   }

   removed {
     from = tenzir_organization_member.terraform
     lifecycle {
       destroy = false
     }
   }
   ```

3. Review the plan. Expect only two forgotten resources, **no** creates,
   changes, replacements or destroys. Stop if anything else changes.
   Do not simply delete the declarations or destroy either resource.
   If the endpoints have already retired, back up state and use
   `terraform state rm` on those two exact addresses instead, together with
   removing their declarations, before a refresh. Never remove the
   organization or role from state.

Invite new members through the platform and manage roles with
`tenzir_role_assignment` after detaching the membership.

### Resources

- `tenzir_workspace`
- `tenzir_organization`
- `tenzir_organization_member` and `tenzir_demo_organization` (deprecated)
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

With `TF_ACC` set, `TestContract` checks the client's public API operations
against the platform's `openapi.json`. `TestAccOrganizationAsAdministrator`
covers the operator-only calls made by the two deprecated setup resources.

Run that test **only on a disposable platform** with the legacy setup
endpoints and no demo configured. It temporarily sets the demo and adds a
member. To include it in `make testacc`, set:

- `TENZIR_TEST_ADMINISTRATOR=1` to opt in.
- `TENZIR_TEST_ORGANIZATION` to an existing Complimentary organization
  owned by the caller.
- `TENZIR_API_KEY` to a key with the caller's demo automation
  (`sys.demo-automation`) and organization permissions.
- `TENZIR_TEST_MEMBER_USER_ID` to the ID of another test user who is not
  yet a member.

To run the public contract check against a local OpenAPI file:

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
