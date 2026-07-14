package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/pulumi/pulumi-command/sdk/go/command/local"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// provisionContabo creates a Contabo VPS with Dokploy installed via cloud-init.
//
// Contabo has no official Pulumi (or Terraform-grade) provider, and no
// equivalent of Hetzner's cloud firewall or detachable block volumes - this
// talks to Contabo's REST API directly via the official `pulumi-command`
// provider (command.local.Command), which still gives real `pulumi up` /
// `preview` / `destroy` tracked in Pulumi state, just via curl+jq instead of
// a typed SDK. The machine running `pulumi up` (your laptop or the CI
// runner) needs `curl` and `jq` installed.
//
// IMPORTANT - billing: Contabo VPS are monthly contract periods, not hourly.
// `pulumi destroy` here cancels the contract; it does not instantly free the
// box or refund the current period. This is meant for `prod` cost savings,
// NOT the disposable dev workflow - keep dev on Hetzner for that.
//
// NOTE: written without live access to Contabo's API docs
// (https://api.contabo.com/) - double check endpoint paths and field names
// (auth flow, instance payload shape, status field names) before relying on
// this, and adjust to match if they've drifted.
func provisionContabo(ctx *pulumi.Context, cfg *config.Config, environment string, name func(string) string) (pulumi.StringOutput, pulumi.StringOutput, error) {
	var empty pulumi.StringOutput

	productId := cfg.Require("contaboProductId")     // e.g. "V91" - see Contabo's product list
	region := cfg.Require("contaboRegion")            // e.g. "EU"
	imageId := cfg.Require("contaboImageId")          // Contabo image UUID, from GET /v1/compute/images
	period := cfg.Require("contaboPeriod")            // contract length in months, e.g. "1"
	sshSecretId := cfg.Require("contaboSshSecretId")  // pre-created once via Contabo panel: Account -> SSH Keys
	allowedSshCidr := cfg.Require("allowedSshCidr")

	clientId := cfg.RequireSecret("contaboClientId")
	clientSecret := cfg.RequireSecret("contaboClientSecret")
	apiUser := cfg.RequireSecret("contaboApiUser")
	apiPassword := cfg.RequireSecret("contaboApiPassword")

	cloudInit, err := renderCloudInit(cloudInitData{HasVolume: false, AllowedSshCidr: allowedSshCidr})
	if err != nil {
		return empty, empty, err
	}
	cloudInitB64 := base64.StdEncoding.EncodeToString([]byte(cloudInit))
	instanceName := name("server")

	createScript := `set -euo pipefail
TOKEN=$(curl -sf -X POST "https://auth.contabo.com/auth/realms/contabo/protocol/openid-connect/token" \
  -d "client_id=$CNTB_CLIENT_ID" -d "client_secret=$CNTB_CLIENT_SECRET" \
  -d "username=$CNTB_API_USER" -d "password=$CNTB_API_PASSWORD" \
  -d "grant_type=password" | jq -r .access_token)

REQID=$(cat /proc/sys/kernel/random/uuid)
PAYLOAD=$(jq -n \
  --arg displayName "$INSTANCE_NAME" \
  --arg productId "$PRODUCT_ID" \
  --arg region "$REGION" \
  --arg imageId "$IMAGE_ID" \
  --argjson period "$PERIOD" \
  --argjson sshKeys "[$SSH_SECRET_ID]" \
  --arg userData "$CLOUDINIT_B64" \
  '{displayName:$displayName, productId:$productId, region:$region, imageId:$imageId, period:$period, sshKeys:$sshKeys, userData:$userData}')

RESP=$(curl -sf -X POST "https://api.contabo.com/v1/compute/instances" \
  -H "Authorization: Bearer $TOKEN" -H "x-request-id: $REQID" -H "Content-Type: application/json" \
  -d "$PAYLOAD")
INSTANCE_ID=$(echo "$RESP" | jq -r '.data[0].instanceId')

# Instance creation is async - poll until running with a public IP.
for i in $(seq 1 60); do
  STATUS_RESP=$(curl -sf -H "Authorization: Bearer $TOKEN" "https://api.contabo.com/v1/compute/instances/$INSTANCE_ID")
  STATUS=$(echo "$STATUS_RESP" | jq -r '.data[0].status')
  IP=$(echo "$STATUS_RESP" | jq -r '.data[0].ipConfig.v4.ip // empty')
  if [ "$STATUS" = "running" ] && [ -n "$IP" ]; then
    break
  fi
  sleep 10
done

if [ -z "${IP:-}" ]; then
  echo "Instance did not reach 'running' with an IP in time" >&2
  exit 1
fi

jq -n --arg instanceId "$INSTANCE_ID" --arg ip "$IP" '{instanceId:$instanceId, ip:$ip}'
`

	deleteScript := `set -euo pipefail
TOKEN=$(curl -sf -X POST "https://auth.contabo.com/auth/realms/contabo/protocol/openid-connect/token" \
  -d "client_id=$CNTB_CLIENT_ID" -d "client_secret=$CNTB_CLIENT_SECRET" \
  -d "username=$CNTB_API_USER" -d "password=$CNTB_API_PASSWORD" \
  -d "grant_type=password" | jq -r .access_token)

# Look up by name rather than relying on state, so delete is idempotent even
# if state is out of sync.
INSTANCE_ID=$(curl -sf -H "Authorization: Bearer $TOKEN" \
  "https://api.contabo.com/v1/compute/instances?name=$INSTANCE_NAME" | jq -r '.data[0].instanceId // empty')

if [ -z "$INSTANCE_ID" ]; then
  echo "No instance found named $INSTANCE_NAME, nothing to cancel" >&2
  exit 0
fi

REQID=$(cat /proc/sys/kernel/random/uuid)
curl -sf -X DELETE -H "Authorization: Bearer $TOKEN" -H "x-request-id: $REQID" \
  "https://api.contabo.com/v1/compute/instances/$INSTANCE_ID"
echo "Cancelled instance $INSTANCE_ID (Contabo contract cancellation takes effect at period end - no refund)" >&2
`

	instance, err := local.NewCommand(ctx, name("instance"), &local.CommandArgs{
		Create: pulumi.String(createScript).ToStringPtrOutput(),
		Delete: pulumi.String(deleteScript).ToStringPtrOutput(),
		Environment: pulumi.StringMap{
			"CNTB_CLIENT_ID":     clientId,
			"CNTB_CLIENT_SECRET": clientSecret,
			"CNTB_API_USER":      apiUser,
			"CNTB_API_PASSWORD":  apiPassword,
			"INSTANCE_NAME":      pulumi.String(instanceName),
			"PRODUCT_ID":         pulumi.String(productId),
			"REGION":             pulumi.String(region),
			"IMAGE_ID":           pulumi.String(imageId),
			"PERIOD":             pulumi.String(period),
			"SSH_SECRET_ID":      pulumi.String(sshSecretId),
			"CLOUDINIT_B64":      pulumi.String(cloudInitB64),
		},
	})
	if err != nil {
		return empty, empty, err
	}

	type instanceResult struct {
		InstanceId string `json:"instanceId"`
		Ip         string `json:"ip"`
	}

	ip := instance.Stdout.ApplyT(func(out string) (string, error) {
		var r instanceResult
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			return "", fmt.Errorf("parsing contabo create output %q: %w", out, err)
		}
		return r.Ip, nil
	}).(pulumi.StringOutput)

	dokployUrl := ip.ApplyT(func(ip string) string {
		return fmt.Sprintf("http://%s:3000", ip)
	}).(pulumi.StringOutput)

	return ip, dokployUrl, nil
}
