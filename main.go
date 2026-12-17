// terraform-provider-aireserve manages an AI Reserve organization (teams,
// members, budgets, API keys, provider credentials, policies, routing, branding
// and trace export destinations) over the admin API.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/provider"
)

// version is set by goreleaser (-X main.version=…); "dev" for a local build.
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run with support for debuggers (delve) attached")
	flag.Parse()

	admin.Version = version
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/Audacity-Investments/aireserve",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
