// Package main is the deployment's migration step. The command itself is the framework's
// (deployment.Main); pkg/deploy declares what it runs over.
package main

import (
	"github.com/impulseframework/harbor/pkg/deploy"
	"github.com/impulseframework/impulse/deployment"
)

func main() {
	deployment.Main(deploy.Command())
}
