# Plan: provider v2 for the new Tenzir platform

The new platform lives in `tenzir/mono` under `platform/`. Its REST API is
declared with Effect `HttpApi` in `platform/services/shared/api/groups/*.ts`
and served under `/api`. A running backend serves the OpenAPI document at
`/api/openapi.json`.

## Versioning

- The provider name stays `tenzir/tenzir`. The next release is `v1.0.0`, a
  breaking release that removes every v1-platform resource.
- `v1.0.0` keeps the Go module path free of `/v2`. Nobody imports this
  module, but the path must match the major version.
- A `release/v0.1` branch receives fixes for the old platform. Users stay on
  the old platform with `version = "~> 0.1"`.
- The README and the registry docs gain an upgrade note: this is a new
  platform, there is no state migration, and old resources must be
  re-imported or recreated.

## Provider configuration

The attributes mirror the platform CLI (`platform/tools/platform-cli/README.md`):

| Attribute | Environment variable | Meaning |
|---|---|---|
| `url` | `TENZIR_PLATFORM_URL` | Platform base URL; default `https://platform.tenzir.dev` |
| `api_key` | `TENZIR_API_KEY` | `tnzu_…` key, sent as `x-tenzir-api-key` |
| `token` | `TENZIR_TOKEN` | OIDC bearer token, sent as `Authorization: Bearer` |

- The provider reads `GET /.well-known/tenzir-platform` to find `apiUrl`.
- `api_key` and `token` conflict, because the platform rejects requests that
  carry both.
- `stage`, `service_token`, `organization_id` and the key-exchange dance of
  v1 all go away.

### Identity

For now, Terraform logs in with a user's API key. Its policy is intersected
with that user's permissions, so the user needs every right Terraform uses.
Service accounts replace this later, under a separate plan; the provider
needs no change for that beyond accepting their keys.

Locking a workspace to Terraform should be a role grant to the Terraform
identity, not a "managed" flag.

## Client

- `internal/client/` is rewritten as a small hand-written Go client: one file
  per API group, typed request and response structs, and one error type that
  carries the HTTP status and the Effect error `_tag`.
- Generating Go from `/api/openapi.json` is not worth it yet. Effect emits
  OpenAPI 3.1 with tagged unions, tuple-encoded policies and three-state
  optionals, which Go generators handle poorly.
- A contract test fetches `openapi.json` from the dev stack and checks that
  every public method/path pair the client uses still exists.

## Resources

IDs are UUIDs in state. Paths accept an ID or a slug. Every resource supports
`terraform import`, and imports resolve slugs to IDs.

Attributes that name a parent, such as `organization_id`, take an ID or a
slug too. The state keeps the form that created the resource, or the IDs of
an import, and the private state records the IDs, which reads, updates and
deletes use, so a slug change outside Terraform breaks nothing. The plan
compares parents by ID:

- Another form of the same parent plans no change, and writes nothing.
- Another parent forces replacement.
- A configured slug that names no parent, or since a rename another one, fails
  the plan rather than replacing the resource. A parent that the same apply
  renames or creates therefore needs its ID.

### Phase 1: workspace and access

| Resource | API | Notes |
|---|---|---|
| `tenzir_workspace` | `…/workspaces`, `…/update`, `DELETE` | Delete fails while deployments exist; surface the API's error |
| `tenzir_role` | `…/roles`, `…/update`, `DELETE` | `policy` is a JSON string with semantic equality, because the server normalizes policies |
| `tenzir_role_assignment` | `POST …/members/:member/roles`, `DELETE …/members/:member/roles/:role` | Create and delete only; both are idempotent |
| `tenzir_api_key` | `POST /users/:user/api-keys`, `revoke`, `set-policy`, `rename` | `name` is required and must not be blank; `key` is only known at create time; delete revokes |
| `tenzir_secret` | org, workspace and deployment scopes | One resource with `organization_id`, `workspace_id` and `deployment_id`; the most specific one sets the scope. `value` is write-only (Terraform 1.11+), so `value_version` triggers a rewrite after it changes; a `version` that moved outside Terraform plans a rewrite too |
| `tenzir_ingest_endpoint` | `…/ingest-endpoints` | `name` forces replacement; `token` is sensitive and readable |

Data sources: `tenzir_organization`, `tenzir_workspace`, `tenzir_members`,
`tenzir_roles`, `tenzir_deployment_types`, `tenzir_deployment_images`.

`tenzir_organization` was only a data source in phase 1. Creating an
organization needs a user identity, and its delete is refused while the
organization holds anything. It is a resource too since administrators can
provision organizations, as are `tenzir_organization_member` and the
`tenzir_current_user` data source, for the account that manages such an
organization; see open item 6.

### Phase 2: deployments

| Resource | API | Notes |
|---|---|---|
| `tenzir_deployment` | `POST …/deployments`, `rename`, `tracker/update`, `DELETE` | Self-hosted. `name` renames in place; `branch` and `auto_deploy` update through `POST tracker/update`. Read takes `GET …/details` |
| `tenzir_hosted_deployment` | `POST …/hosted-deployments`, `rename`, `tracker/update`, `change-type`, `DELETE` | `size` updates in place (restart); `region` forces replacement. The platform does not report `image`, so the state keeps the configured one; changing it forces replacement, except after an import, where it is null. Create waits until `reachable`, with a `create` timeout |
| `tenzir_deployment_key` | `POST …/rotate-key` | Mints a key on create and when `triggers` change; `key` is sensitive. Destroy only drops it from the state. A separate resource, because minting locks out whatever runs with the previous key on its next reconnect |

The two kinds stay separate resources: their create calls and mutable fields
differ. Delete retries a 503, which the platform answers while Kafka is
unavailable.

The `tenzir_deployment` data source reads the live status, such as
`reachable`, `version` and `last_seen`, which the resources leave out of
their state so that it does not drift on every refresh.

The dev stack hosts no deployments, so a stand-in platform in the tests drives
`tenzir_hosted_deployment`; against the dev stack, the test checks that the
refusal reaches the user.

### Phase 3: configuration

Pipelines and packages live in the workspace's git repository. In phases 1
and 2, Terraform only points deployments at a branch.

Phase 3 adds `tenzir_configuration_file`: one file on one branch of a
workspace, keyed by `(workspace, branch, path)`. Create, update and delete
each make one commit with `POST …/branches/:branch/commits`, whose
`expectedHead` is the tip that the provider read the file at. Read takes the
file at the branch tip (`file-tree`, then `file` at its commit), and drops
the resource when the file or branch is gone. The import ID is `<organization>/<workspace>/<branch>:<path>`; Git
refuses a colon in a branch name, so the first colon ends the branch.

- The provider does not touch drafts, so a user's unpublished edits in the
  web UI stay as they are.
- A `HeadMoved` refusal carries the new tip. The provider reads the file
  there again, adopts content that already matches, and otherwise commits
  against it, for at most three attempts. Two Terraform runs on one branch
  race only there.
- Writes to one branch wait for each other within the provider's process, so
  that a run with many files on one branch does not spend its attempts on
  its own commits.
- A write that changes nothing commits nothing. Creating a file that exists
  with other content fails and points at import; identical content is adopted.
- `commit` records the commit of the last write. Only a content change plans a
  new one, so later commits to other files cause no diff.
- Paths that the platform refuses to save, or that deployments refuse
  (`package.yaml`, `package.lock`, `src/`, `packages/<file>`, non-`.tql`
  files under `pipelines/`), fail at plan time. After a write, the provider
  warns with the `problem` from `GET …/pipelines?branch=`, because the commit
  itself does not validate the layout.

## Platform changes this needs (in `tenzir/mono`)

1. Done: `GET …/deployments/:id/details` returns the tracker, hosting
   kind, size and region, so `Read` can detect drift without a list call.
2. Done: a single-secret `GET` for each scope, instead of filtering the list.
3. Done: `POST …/deployments/:id/rename` renames a deployment under
   `Deployment.rename`. `/update` instead updates a hosted deployment's build
   and requires an offered `version`; Terraform does not call it.
4. Open: creating a deployment accepts a branch without commits, which
   `POST …/tracker/update` refuses, so a typo surfaces only on the next change.
5. Open: the platform does not report a hosted deployment's image.
6. Done: `POST /api/organizations` creates an organization without members,
   on the provisioned plan, which bills nothing and which nobody in the
   organization can change. It needs `Root.createOrganization`, which only
   `sys.admin` holds. `tenzir_organization` with `plan = "provisioned"` uses it.
   Without `plan`, the provider resolves its authenticated user through
   `GET /api/account`, then calls `POST /api/users/:userId/organizations`
   under `User.createOrganization` on that user to create a Community
   organization with that user as its sole owner. Both requests carry only
   organization metadata. Changing `plan` replaces the organization,
   because the platform moves no organization onto or off the
   provisioned plan. `POST …/members` adds an existing user with roles,
   without an invitation, under `Organization.addMember`, which only
   `sys.admin` holds: `tenzir_organization_member` uses it to make the
   managing account, from `tenzir_current_user` (`GET /account`), the owner
   of an organization it provisioned. Other users are not managed by
   Terraform: they come and go, and join an organization by invitation or,
   for the demo, by signing up. Which organization is the demo, and the role
   its visitors get, is internal (`/internal/onboarding/setup-demo-org`, only
   `sys.admin`), and so is `tenzir_demo_organization`.
7. Done: `POST …/branches/:branch/commits` commits changes against an
   expected head, without a draft, under `WorkspaceBranch.commitChanges`,
   which branch protection governs. A commit names a
   user as its author, so it takes a user or a user's API key; service
   accounts can write configuration files once they can hold
   `WorkspaceBranch.commitChanges` and author commits.

## Tests

- Unit tests cover the client's error decoding, request contracts, resource
  behavior and policy equality. `TENZIR_OPENAPI_FILE` points the contract test
  at a locally generated platform OpenAPI document to check public method/path
  pairs offline. The administrator acceptance test covers the operator-only
  calls; see the README.
- Acceptance tests (`TF_ACC=1`) run against a local dev stack from
  `tenzir/mono`. One test per resource does create, import, update and
  delete. They don't restate the schema.
- CI runs the acceptance tests against a preview environment once service
  accounts exist.

## Access paths

- REST API: yes; the provider is a REST client.
- RBAC: yes; every call goes through the identity's policy, and the docs list
  the actions each resource needs.
- MCP, web UI, CLI and TQL: not affected.
- Docs: regenerate `docs/` with `tfplugindocs`, and rewrite `examples/` for
  the new resources.

## Order of work

1. Delete the v1 resources and the v1 client; add the new provider
   configuration and the discovery call.
2. Client and phase 1 resources, with acceptance tests against the dev stack.
3. Platform: endpoint changes 1–3, in `tenzir/mono`.
4. Phase 2 resources.
5. Phase 3 resource.
6. Docs, examples, upgrade note, `release/v0.1` branch, tag `v1.0.0`.
