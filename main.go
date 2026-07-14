package main

import (
	"fmt"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

func main() {
	pulumi.Run(func(ctx *pulumi.Context) error {
		cfg := config.New(ctx, "")

		environment := cfg.Require("environment")             // "dev" | "prod"
		provider := cfg.Get("provider")                       // "hetzner" (default) | "contabo"
		if provider == "" {
			provider = "hetzner"
		}

		name := func(suffix string) string {
			return fmt.Sprintf("tct-%s-%s", environment, suffix)
		}

		var serverIp, dokployUrl pulumi.StringOutput
		var err error

		switch provider {
		case "hetzner":
			serverIp, dokployUrl, err = provisionHetzner(ctx, cfg, environment, name)
		case "contabo":
			serverIp, dokployUrl, err = provisionContabo(ctx, cfg, environment, name)
		default:
			return fmt.Errorf("unknown provider %q: must be \"hetzner\" or \"contabo\"", provider)
		}
		if err != nil {
			return err
		}

		ctx.Export("provider", pulumi.String(provider))
		ctx.Export("serverIp", serverIp)
		ctx.Export("sshCommand", serverIp.ApplyT(func(ip string) string {
			return fmt.Sprintf("ssh root@%s", ip)
		}).(pulumi.StringOutput))
		ctx.Export("dokployUrl", dokployUrl)

		return nil
	})
}
