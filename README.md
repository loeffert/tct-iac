# tct-iac

Pulumi (Go) infrastructure for TC Thalkirchen: a Hetzner Cloud VPS running
[Dokploy](https://dokploy.com), which in turn hosts our Next.js apps
(built from GitHub repos), Supabase, and Directus.

Pulumi's job stops at "a server with Dokploy installed and reachable."
Everything above that (apps, databases, domains inside Dokploy) is managed
in the Dokploy UI/API, not here — that's the whole point of using Dokploy.

## Stacks

| Stack | Purpose | Server | Persistent volume | Floating IP |
|---|---|---|---|---|
| `dev`  | throwaway, spin up/destroy freely | cx22  | none | no |
| `prod` | long-running | cpx31 | 50GB at `/etc/dokploy` | yes |

Dev has no data volume on purpose — it's meant to be destroyed. Prod's
volume survives `pulumi up` recreating the server, so a bad `pulumi up`
doesn't lose your Dokploy state/app data.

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
main.go                       # all Hetzner resources (key, firewall, volume, server, floating IP)
cloudinit/install.sh.tpl      # first-boot script: mounts data volume (if any), installs Dokploy
Pulumi.yaml                   # project file
Pulumi.dev.yaml/.prod.yaml    # per-stack config (server size, location, volume, etc.)
Makefile                      # login/up/down/preview shortcuts
.github/workflows/            # PR preview + one-click dev up/destroy
```
