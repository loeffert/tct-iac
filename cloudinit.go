package main

import (
	"bytes"
	_ "embed"
	"text/template"
)

//go:embed cloudinit/install.sh.tpl
var cloudInitTpl string

type cloudInitData struct {
	HasVolume      bool
	VolumeDevice   string
	AllowedSshCidr string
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
