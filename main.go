package main

import (
	_ "embed"
	"bytes"
	"fmt"
	"strconv"
	"text/template"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
	"github.com/pulumiverse/pulumi-hcloud/sdk/go/hcloud"
)

//go:embed cloudinit/install.sh.tpl
var cloudInitTpl string

type cloudInitData struct {
	HasVolume    bool
	VolumeDevice string
}

func renderCloudInit(d cloudInitData) (string, error) {
	tpl, err := template.New("cloudinit").Parse(cloudInitTpl)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, d); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func main() {
	pulumi.Run(func(ctx *pulumi.Context) error {
		cfg := config.New(ctx, "")

		environment := cfg.Require("environment")      // "dev" | "prod"
		serverType := cfg.Require("serverType")         // e.g. cx22, cpx31
		location := cfg.Require("location")             // e.g. nbg1, fsn1, hel1
		allowedSshCidr := cfg.Require("allowedSshCidr") // your IP/range
		sshPublicKey := cfg.Require("sshPublicKey")
		dataVolumeGb := cfg.RequireInt("dataVolumeGb")
		useFloatingIp := cfg.RequireBool("useFloatingIp")

		name := func(suffix string) string {
			return fmt.Sprintf("tct-%s-%s", environment, suffix)
		}

		// --- SSH key --------------------------------------------------------
		sshKey, err := hcloud.NewSshKey(ctx, name("key"), &hcloud.SshKeyArgs{
			Name:      pulumi.String(name("key")),
			PublicKey: pulumi.String(sshPublicKey),
		})
		if err != nil {
			return err
		}

		// --- Firewall ---------------------------------------------------------
		// SSH restricted to allowedSshCidr, HTTP/HTTPS open, Dokploy dashboard
		// (3000) restricted to allowedSshCidr too - don't expose the admin
		// panel to the world.
		firewall, err := hcloud.NewFirewall(ctx, name("fw"), &hcloud.FirewallArgs{
			Name: pulumi.String(name("fw")),
			Rules: hcloud.FirewallRuleArray{
				&hcloud.FirewallRuleArgs{
					Direction: pulumi.String("in"),
					Protocol:  pulumi.String("tcp"),
					Port:      pulumi.String("22"),
					SourceIps: pulumi.StringArray{pulumi.String(allowedSshCidr)},
				},
				&hcloud.FirewallRuleArgs{
					Direction: pulumi.String("in"),
					Protocol:  pulumi.String("tcp"),
					Port:      pulumi.String("80"),
					SourceIps: pulumi.StringArray{pulumi.String("0.0.0.0/0"), pulumi.String("::/0")},
				},
				&hcloud.FirewallRuleArgs{
					Direction: pulumi.String("in"),
					Protocol:  pulumi.String("tcp"),
					Port:      pulumi.String("443"),
					SourceIps: pulumi.StringArray{pulumi.String("0.0.0.0/0"), pulumi.String("::/0")},
				},
				&hcloud.FirewallRuleArgs{
					Direction: pulumi.String("in"),
					Protocol:  pulumi.String("tcp"),
					Port:      pulumi.String("3000"),
					SourceIps: pulumi.StringArray{pulumi.String(allowedSshCidr)},
				},
			},
		})
		if err != nil {
			return err
		}

		// --- Optional persistent data volume (prod) --------------------------
		hasVolume := dataVolumeGb > 0
		var volume *hcloud.Volume
		var volumeDevice pulumi.StringOutput
		if hasVolume {
			volume, err = hcloud.NewVolume(ctx, name("data"), &hcloud.VolumeArgs{
				Name:     pulumi.String(name("data")),
				Size:     pulumi.Int(dataVolumeGb),
				Location: pulumi.String(location),
			})
			if err != nil {
				return err
			}
			volumeDevice = volume.LinuxDevice
		}

		// user_data depends on the (possibly unknown-until-apply) volume
		// device path, so it's built as a Pulumi Output.
		var userData pulumi.StringOutput
		if hasVolume {
			userData = volumeDevice.ApplyT(func(dev string) (string, error) {
				return renderCloudInit(cloudInitData{HasVolume: true, VolumeDevice: dev})
			}).(pulumi.StringOutput)
		} else {
			rendered, err := renderCloudInit(cloudInitData{HasVolume: false})
			if err != nil {
				return err
			}
			userData = pulumi.String(rendered).ToStringOutput()
		}

		// --- Server -----------------------------------------------------------
		server, err := hcloud.NewServer(ctx, name("server"), &hcloud.ServerArgs{
			Name:       pulumi.String(name("server")),
			ServerType: pulumi.String(serverType),
			Location:   pulumi.String(location),
			Image:      pulumi.String("ubuntu-24.04"),
			SshKeys:    pulumi.StringArray{sshKey.ID()},
			FirewallIds: pulumi.IntArray{
				firewall.ID().ApplyT(func(id string) (int, error) {
					return strconv.Atoi(id)
				}).(pulumi.IntOutput),
			},
			UserData: userData,
			Labels: pulumi.StringMap{
				"environment": pulumi.String(environment),
				"managed-by":  pulumi.String("pulumi"),
				"project":     pulumi.String("tct-iac"),
			},
		}, pulumi.DependsOn([]pulumi.Resource{firewall}))
		if err != nil {
			return err
		}

		if hasVolume {
			_, err = hcloud.NewVolumeAttachment(ctx, name("data-attach"), &hcloud.VolumeAttachmentArgs{
				VolumeId: volume.ID(),
				ServerId: server.ID(),
				Automount: pulumi.Bool(false),
			})
			if err != nil {
				return err
			}
		}

		// --- Optional floating IP (prod) --------------------------------------
		var floatingIpAddr pulumi.StringOutput
		if useFloatingIp {
			fip, err := hcloud.NewFloatingIp(ctx, name("fip"), &hcloud.FloatingIpArgs{
				Type:     pulumi.String("ipv4"),
				HomeLocation: pulumi.String(location),
			})
			if err != nil {
				return err
			}
			_, err = hcloud.NewFloatingIpAssignment(ctx, name("fip-assign"), &hcloud.FloatingIpAssignmentArgs{
				FloatingIpId: fip.ID(),
				ServerId:     server.ID(),
			})
			if err != nil {
				return err
			}
			floatingIpAddr = fip.IpAddress
		}

		ctx.Export("serverIp", server.Ipv4Address)
		ctx.Export("sshCommand", server.Ipv4Address.ApplyT(func(ip string) string {
			return fmt.Sprintf("ssh root@%s", ip)
		}).(pulumi.StringOutput))
		ctx.Export("dokployUrl", server.Ipv4Address.ApplyT(func(ip string) string {
			return fmt.Sprintf("http://%s:3000", ip)
		}).(pulumi.StringOutput))
		if useFloatingIp {
			ctx.Export("floatingIp", floatingIpAddr)
		}

		return nil
	})
}
