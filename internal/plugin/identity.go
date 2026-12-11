package plugin

import (
	"context"

	"github.com/cloudnative-pg/cnpg-i/pkg/identity"
)

const Name = "pgbouncer-sidecar.paradedb.com"

type Identity struct {
	identity.UnimplementedIdentityServer
}

func (*Identity) GetPluginMetadata(context.Context, *identity.GetPluginMetadataRequest) (*identity.GetPluginMetadataResponse, error) {
	return &identity.GetPluginMetadataResponse{
		Name:        Name,
		Version:     "0.1.0",
		DisplayName: "PgBouncer Sidecar",
		Description: "Runs PgBouncer alongside each PostgreSQL instance",
		Maturity:    "alpha",
	}, nil
}

func (*Identity) GetPluginCapabilities(context.Context, *identity.GetPluginCapabilitiesRequest) (*identity.GetPluginCapabilitiesResponse, error) {
	return &identity.GetPluginCapabilitiesResponse{
		Capabilities: []*identity.PluginCapability{{
			Type: &identity.PluginCapability_Service_{
				Service: &identity.PluginCapability_Service{Type: identity.PluginCapability_Service_TYPE_LIFECYCLE_SERVICE},
			},
		}},
	}, nil
}

func (*Identity) Probe(context.Context, *identity.ProbeRequest) (*identity.ProbeResponse, error) {
	return &identity.ProbeResponse{Ready: true}, nil
}
