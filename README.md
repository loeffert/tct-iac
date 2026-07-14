# tct-iac

Pulumi (Go) infrastructure for TC Thalkirchen: a Hetzner Cloud VPS running
[Dokploy](https://dokploy.com), which in turn hosts our Next.js apps
(built from GitHub repos), Supabase, and Directus.

Pulumi's job stops at "a server with Dokploy installed and reachable."
Everything above that (apps, databases, domains inside Dokploy) is managed
in the Dokploy UI/API, not here — that's the whole point of using Dokploy.

## Stacks

| Stack | Provider | Purpose | Server | Persistent volume | Floating/stable IP |
|---|---|---|---|---|---|
| `dev`  | Hetzner | throwaway, spin up/destroy freely | cx22  | none | no |
| `prod` | Hetzner | long-running | cpx31 | 50GB at `/etc/dokploy` | yes |
| `prod-contabo` (example, opt-in) | Contabo | long-running, cheaper | see below | none yet | no |

Dev has no data volume on purpose — it's meant to be destroyed. Prod's
volume survives `pulumi up` recreating the server, so a bad `pulumi up`
doesn't lose your Dokploy state/app data.

**Why dev stays on Hetzner:** Hetzner bills hourly and `pulumi destroy`
frees the server (and the meter) immediately. Contabo bills in monthly
contract periods — `pulumi destroy` there cancels the contract but doesn't
refund the period or necessarily free the box right away. Good for a
cheaper prod box you don't churn, bad fit for "spin up for an afternoon and
kill it."

### Contabo notes

Contabo has no official Pulumi/Terraform-grade provider, so `contabo.go`
talks to Contabo's REST API directly via the official `pulumi-command`
provider (shelling out to `curl`/`jq`, tracked as real Pulumi resources —
`pulumi up`/`preview`/`destroy` all work). This means:

- The machine running `pulumi up` (your laptop or the CI runner) needs
  `curl` and `jq` installed.
- No cloud firewall or detachable block volumes like Hetzner has — the
  box's own `ufw` (configured by cloud-init) is the only firewall, and
  there's no persistent-volume story yet for a Contabo prod box.
- You need a Contabo OAuth2 client (client ID/secret from the Contabo
  panel) *and* your Contabo account username/password — Contabo's API
  requires both.
- Upload your SSH key once via the Contabo panel/API (Account → SSH Keys)
  and put the resulting ID in `contaboSshSecretId`.
- The exact API request/response shape in `contabo.go` was written without
  live access to Contabo's docs — verify against
  [api.contabo.com](https://api.contabo.com/) before trusting it in prod.

To try it: `pulumi stack init prod-contabo`, fill in the placeholders in
`Pulumi.prod-contabo.yaml`, `pulumi stack select prod-contabo && pulumi up`.

## Secrets — two separate layers

- **Infra secrets** (cloud provider tokens, state-backend keys, Contabo
  credentials): `pulumi config set --secret <key> <value>`. Pulumi encrypts
  these into the stack config using `PULUMI_CONFIG_PASSPHRASE` (see below —
  the S3 backend has no managed secrets service, so the passphrase is what
  protects them). For CI, the same values live as GitHub Actions secrets.
- **App secrets** (Next.js env vars, Supabase keys, Directus config, DB
  passwords): these live in **Dokploy's own per-app environment variables
  UI**, not here. Pulumi's job stops at "a server exists with Dokploy on
  it" — rotating one app's API key shouldn't require a `pulumi up`.

## One-time setup

1. **Hetzner API token**: create one in the Hetzner Cloud console (Security →
   API Tokens), export as `HCLOUD_TOKEN`.
2. **State backend** (S3-compatible, e.g. a Hetzner Object Storage bucket):
   ```bash
   export AWS_ACCESS_KEY_ID=...      # Hetzner Object Storage access key
   export AWS_SECRET_ACCESS_KEY=...  # Hetzner Object Storage secret key
   export TCT_STATE_BUCKET=tct-iac-state
   export TCT_STATE_ENDPOINT=https://fsn1.your-objectstorage.com
   export TCT_STATE_REGION=fsn1
   export PULUMI_CONFIG_PASSPHRASE=...  # encrypts secrets in state - S3 backends have no managed secrets service
   make login
   ```
3. `go mod tidy` (fetches the Pulumi SDK + hcloud provider - not run in this
   PR since this environment has no Go toolchain/network access to the
   module proxy; run it once locally or let CI do it).
4. Put your real SSH public key and a tightened `allowedSshCidr` (your IP,
   not `0.0.0.0/0`) into `Pulumi.dev.yaml` / `Pulumi.prod.yaml`.
5. `pulumi stack init dev` and `pulumi stack init prod` (once, if not already
   created against the backend).

## Day to day

```bash
make dev-up        # spin up a fresh dev box + Dokploy in a few minutes
make dev-down       # tear it down completely - stop paying for it
make dev-preview    # see what would change first

make prod-preview
make prod-up
# no `prod-down` target on purpose - destroy prod by hand if you really mean it
```

Or trigger `dev-lifecycle` from the Actions tab for one-click up/destroy
without a local Pulumi install (handy from a phone).

## Updating Dokploy itself

The install script (`cloudinit/install.sh.tpl`) only runs cloud-init once,
on first boot. To upgrade Dokploy on an existing box, SSH in and follow
[Dokploy's own update instructions](https://docs.dokploy.com) (it's a
self-updating Docker Swarm stack), no Pulumi changes needed. A `pulumi up`
on a stack with no infra changes is a no-op, so this repo doesn't fight
with in-place Dokploy upgrades.

## Security notes

- The Dokploy dashboard (port 3000) and SSH are both restricted to
  `allowedSshCidr` via the Hetzner Firewall - set this to your actual IP
  before applying, then put Dokploy behind its own auth on top of that.
- `sshPublicKey` values in `Pulumi.*.yaml` are placeholders - replace them.
- GitHub Actions secrets needed for CI: `HCLOUD_TOKEN`, `TCT_STATE_BUCKET`,
  `TCT_STATE_ENDPOINT`, `TCT_STATE_REGION`, `TCT_STATE_ACCESS_KEY`,
  `TCT_STATE_SECRET_KEY`, `PULUMI_CONFIG_PASSPHRASE`.

## Layout

```
main.go                       # dispatches to hetzner.go or contabo.go based on the "provider" config
hetzner.go                    # Hetzner resources: ssh key, firewall, server, volume, floating IP
contabo.go                    # Contabo VPS via pulumi-command wrapping their REST API
cloudinit.go / cloudinit/install.sh.tpl  # shared first-boot script: mounts data volume (if any), installs Dokploy
Pulumi.yaml                   # project file
Pulumi.dev.yaml/.prod.yaml/.prod-contabo.yaml  # per-stack config
Makefile                      # login/up/down/preview shortcuts
.github/workflows/            # PR preview + one-click dev up/destroy
```
