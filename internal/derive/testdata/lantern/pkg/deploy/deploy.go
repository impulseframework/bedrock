// Package deploy holds the database steps a deployment runs and the development
// bootstrap reuses: applying the schema migrations, checking the release's role policy
// against what the permission engine's store holds, inviting each auth's first
// administrator while nobody of it holds the Super Administrator role, and bringing the
// feature flags to the release's declarations.
//
// The migrate command itself is the framework's (the deployment package): Command says
// what it runs over. The steps below are the ones the development bootstrap runs itself.
package deploy

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/deployment"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
	consoleresources "github.com/impulseframework/lantern/apps/console/pkg/resources"
	portalresources "github.com/impulseframework/lantern/apps/portal/pkg/resources"
	"github.com/impulseframework/lantern/pkg/auth/staff"
	"github.com/impulseframework/lantern/pkg/config"
	"github.com/impulseframework/lantern/pkg/sharedresources"
)

// Command is the application's migrate command: how its data level opens, its auth and
// its feature flags.
func Command() *deployment.Command[*config.DataConfiguration] {
	return &deployment.Command[*config.DataConfiguration]{
		Database: func(ctx context.Context) (database.Settings, error) {
			settings, err := config.LoadDatabaseSettings(ctx)
			if err != nil {
				return database.Settings{}, errors.Wrap(err, "config.LoadDatabaseSettings()")
			}

			return settings.Settings, nil
		},
		Open:     config.NewDataConfiguration,
		Close:    (*config.DataConfiguration).Close,
		Resource: (*config.DataConfiguration).ResourceClient,
		Auths: []deployment.Auth[*config.DataConfiguration]{
			{
				Name: staff.Name,
				Engine: func(data *config.DataConfiguration) *access.Client {
					return data.Staff().Access()
				},
				Administrator: func(data *config.DataConfiguration) *deployment.Administrator {
					return &deployment.Administrator{Email: data.StaffAdministrator(), Invite: data.Staff().InviteAdministrator, Reinvite: data.Staff().ReinviteAdministrator}
				},
			},
		},
		Features: slices.Concat(consoleresources.Features(), portalresources.Features(), sharedresources.Features()),
	}
}

// MigrationsSource is where the schema migrations live, relative to the module root.
const MigrationsSource = "file://schema/migrations"

// DevSeedSource is the development data (the tenants a developer signs in to), relative
// to the module root: applied by cmd/bootstrap in development and by the migrate
// command with -seed in test environments (the pipeline passes it there and never in
// production), as data migrations tracked apart from the schema, so a seeded database
// takes nothing twice and a new seed file reaches it.
const DevSeedSource = "file://schema/devseed"

// MigrateSchema connects to the existing database and applies every pending schema
// migration. Creating the database is not its business: a deployment's database exists
// before its first migration runs, and cmd/bootstrap creates the emulator's.
func MigrateSchema(ctx context.Context, settings config.DatabaseSettings) error {
	migrator, err := initiator.NewSpannerMigrator(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerMigrator(): %s", settings.DatabasePath())
	}
	defer migrator.Close()

	// A database already at the latest migration is not a failure: the migrator has
	// nothing to apply and returns nil.
	if err := migrator.MigrateUpSchema(ctx, MigrationsSource); err != nil {
		return errors.Wrap(err, "initiator.SpannerMigrator.MigrateUpSchema()")
	}

	return nil
}

// SeedDevelopmentData applies the development seed to the database as data migrations.
// An application without a seed directory, or with an empty one, has nothing to apply.
func SeedDevelopmentData(ctx context.Context, settings config.DatabaseSettings) error {
	files, err := filepath.Glob(filepath.Join(strings.TrimPrefix(DevSeedSource, "file://"), "*.up.sql"))
	if err != nil {
		return errors.Wrap(err, "filepath.Glob()")
	}
	if len(files) == 0 {
		return nil
	}
	migrator, err := initiator.NewSpannerMigrator(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerMigrator(): %s", settings.DatabasePath())
	}
	defer migrator.Close()

	if err := migrator.MigrateUpData(ctx, DevSeedSource); err != nil {
		return errors.Wrap(err, "initiator.SpannerMigrator.MigrateUpData()")
	}

	return nil
}

// CheckRoles reports what the deploy should hear about the named auth's role policy
// before the release takes traffic: the warnings its role file raises, and what its
// store holds that this release cannot use as written (a grant it skips, a custom role a
// default role of the same name shadows, memberships naming a role nothing defines). Each
// is printed on its own "Warning:" line. Nothing is written: the default roles travel with
// the release, which validated them when it opened the engine, so there is nothing to
// reconcile; a store that cannot be read is the error.
func CheckRoles(ctx context.Context, client *access.Client, name string) error {
	warnings, err := client.CheckPolicy(ctx)
	if err != nil {
		return errors.Wrapf(err, "access.Client.CheckPolicy(): the %s auth", name)
	}
	for _, w := range warnings {
		fmt.Printf("Warning: %s\n", w)
	}

	return nil
}

// MigrateFeatures brings the FeatureFlags table to the release's declarations, every
// site's Features() and the shared package's together since the sites share the one table
// (a name declared by two packages is refused): a flag declared for the first time is inserted off, a known flag
// keeps its state and takes the release's description, and a flag the release no longer
// declares is deleted. It runs after the schema migration, so the table exists,
// and after the role check, before the release takes traffic, so every instance's copy
// lists the same flags; the development seed's rows, applied before it, decide a flag's
// state in development and the test environments.
func MigrateFeatures(ctx context.Context, client resource.Client) error {
	declared := slices.Concat(consoleresources.Features(), portalresources.Features(), sharedresources.Features())
	if err := resource.MigrateFeatures(ctx, client, declared); err != nil {
		return errors.Wrap(err, "resource.MigrateFeatures()")
	}
	fmt.Printf("Migrated the feature flags: %d declared\n", len(declared))

	return nil
}
