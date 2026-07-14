package main

import (
	"fmt"
	"strconv"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
	"github.com/pulumiverse/pulumi-hcloud/sdk/go/hcloud"
)

// provisionHetzner creates a Hetzner Cloud VPS with Dokploy installed via
// cloud-init, plus a Hetzner Firewall, optional persistent volume, and
// optional floating IP. Returns (serverIP, dokployURL, err).
func provisionHetzner(ctx *pulumi.Context, cfg *config.Config, environment string, name func(string) string) (pulumi.StringOutput, pulumi.StringOutput, error) {
	serverType := cfg.Require("serverType")
	location := cfg.Require("location")
	allowedSshCidr := cfg.Require("allowedSshCidr")
	sshPublicKey := cfg.Require("sshPublicKey")
	dataVolumeGb := cfg.RequireInt("dataVolumeGb")
	useFloatingIp := cfg.RequireBool("useFloatingIp")

	var empty pulumi.StringOutput

	sshKey, err := hcloud.NewSshKey(ctx, name("key"), &hcloud.SshKeyArgs{
		Name:      pulumi.String(name("key")),
		PublicKey: pulumi.String(sshPublicKey),
	})
	if err != nil {
		return empty, empty, err
	}

	// SSH + Dokploy dashboard (3000) restricted to allowedSshCidr, 80/443 open.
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
		return empty, empty, err
	}

	// Optional persistent data volume (prod).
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
			return empty, empty, err
		}
		volumeDevice = volume.LinuxDevice
	}

	var userData pulumi.StringOutput
	if hasVolume {
		userData = volumeDevice.ApplyT(func(dev string) (string, error) {
			return renderCloudInit(cloudInitData{HasVolume: true, VolumeDevice: dev, AllowedSshCidr: allowedSshCidr})
		}).(pulumi.StringOutput)
	} else {
		rendered, err := renderCloudInit(cloudInitData{HasVolume: false, AllowedSshCidr: allowedSshCidr})
		if err != nil {
			return empty, empty, err
		}
		userData = pulumi.String(rendered).ToStringOutput()
	}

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
		return empty, empty, err
	}

	if hasVolume {
		_, err = hcloud.NewVolumeAttachment(ctx, name("data-attach"), &hcloud.VolumeAttachmentArgs{
			VolumeId:  volume.ID(),
			ServerId:  server.ID(),
			Automount: pulumi.Bool(false),
		})
		if err != nil {
			return empty, empty, err
		}
	}

	if useFloatingIp {
		fip, err := hcloud.NewFloatingIp(ctx, name("fip"), &hcloud.FloatingIpArgs{
			Type:         pulumi.String("ipv4"),
			HomeLocation: pulumi.String(location),
		})
		if err != nil {
			return empty, empty, err
		}
		_, err = hcloud.NewFloatingIpAssignment(ctx, name("fip-assign"), &hcloud.FloatingIpAssignmentArgs{
			FloatingIpId: fip.ID(),
			ServerId:     server.ID(),
		})
		if err != nil {
			return empty, empty, err
		}
		ctx.Export("floatingIp", fip.IpAddress)
	}

	dokployUrl := server.Ipv4Address.ApplyT(func(ip string) string {
		return fmt.Sprintf("http://%s:3000", ip)
	}).(pulumi.StringOutput)

	return server.Ipv4Address, dokployUrl, nil
}
