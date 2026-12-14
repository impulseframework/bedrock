// Package main is the deployment's migration step. The command itself is the framework's
// (deployment.Main); pkg/deploy declares what it runs over.
package main

import (
	"github.com/impulseframework/impulse/deployment"
	"github.com/impulseframework/lantern/pkg/deploy"
)

func main() {
	deployment.Main(deploy.Command())
}
