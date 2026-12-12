// Package deploy declares the application's migrate command. The command itself is the
// framework's (the deployment package): Command says what it runs over.
package deploy

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/beacon/pkg/auth/keepers"
	"github.com/impulseframework/beacon/pkg/config"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/deployment"
	database "github.com/impulseframework/impulse/resource/database/spanner"
)

// Command is the application's migrate command: how its data level opens and its auth.
func Command() *deployment.Command[*config.DataConfiguration] {
	return &deployment.Command[*config.DataConfiguration]{
		Database: func(ctx context.Context) (database.Settings, error) {
			settings, err := config.LoadSpannerSettings(ctx)
			if err != nil {
				return database.Settings{}, errors.Wrap(err, "config.LoadSpannerSettings()")
			}

			return database.Settings{ProjectID: settings.ProjectID, InstanceID: settings.InstanceID, DatabaseName: settings.DatabaseName}, nil
		},
		Open:     config.NewDataConfiguration,
		Close:    (*config.DataConfiguration).Close,
		Resource: (*config.DataConfiguration).ResourceClient,
		Auths: []deployment.Auth[*config.DataConfiguration]{
			{
				Name: keepers.Name,
				Engine: func(data *config.DataConfiguration) *access.Client {
					return data.Keepers().Access()
				},
			},
		},
	}
}
