.PHONY: login dev-up dev-down dev-preview prod-up prod-preview prod-destroy fmt

# One-time: point Pulumi at the S3-compatible state backend (Hetzner Object Storage).
# Requires env vars: AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY (Hetzner S3 keys),
# PULUMI_CONFIG_PASSPHRASE (encrypts secrets in the state file - S3 backends have
# no managed secrets service, so this replaces it).
login:
	pulumi login s3://$${TCT_STATE_BUCKET}?endpoint=$${TCT_STATE_ENDPOINT}&region=$${TCT_STATE_REGION}

dev-preview:
	pulumi stack select dev && pulumi preview

dev-up:
	pulumi stack select dev && pulumi up --yes

dev-down:
	pulumi stack select dev && pulumi destroy --yes

prod-preview:
	pulumi stack select prod && pulumi preview

prod-up:
	pulumi stack select prod && pulumi up --yes

# No prod-destroy on purpose - do that by hand, deliberately.

fmt:
	gofmt -l -w .
