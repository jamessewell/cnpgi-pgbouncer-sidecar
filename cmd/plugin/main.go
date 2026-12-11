package main

import (
	"context"
	"os"

	pluginhttp "github.com/cloudnative-pg/cnpg-i-machinery/pkg/pluginhelper/http"
	"github.com/cloudnative-pg/cnpg-i/pkg/lifecycle"
	"google.golang.org/grpc"

	"pgbouncer-sidecar/internal/plugin"
)

func main() {
	cmd := pluginhttp.CreateMainCmd(&plugin.Identity{}, func(server *grpc.Server) error {
		lifecycle.RegisterOperatorLifecycleServer(server, &plugin.Lifecycle{})
		return nil
	})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		os.Exit(1)
	}
}
