package derive

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/mod/modfile"

	"github.com/impulseframework/impulse/app"
)

func TestMigrateCommand(t *testing.T) {
	t.Parallel()

	const (
		module = "github.com/example/app"
		// declaredMain is the migrate command impulse new writes: the framework's
		// deployment.Main over the command pkg/deploy declares.
		declaredMain = "package main\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/deploy\"\n)\n\nfunc main() {\n\tdeployment.Main(deploy.Command())\n}\n"
		deployFile   = "pkg/deploy/deploy.go"
		mainGo       = migrateDir + "/main.go"
		// seeded is a Seeded field whose function literal constructs the site level.
		seeded = "\t\tSeeded: func(ctx context.Context, _ *config.DataConfiguration, _ io.Writer) error {\n\t\t\t_, err := config.NewSiteConfiguration(ctx)\n\n\t\t\treturn err\n\t\t},\n"
	)
	// declares is pkg/deploy's file declaring the command, its literal on line 10 with
	// the fields given.
	declares := func(fields string) string {
		return "package deploy\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nfunc Command() *deployment.Command[*config.DataConfiguration] {\n\treturn &deployment.Command[*config.DataConfiguration]{\n" + fields + "\t}\n}\n"
	}
	tests := []struct {
		name       string
		files      map[string]string
		wantLevels []string
		wantErr    string
	}{
		{
			name:       "the command declared in a package of its own, Open the data constructor",
			files:      map[string]string{mainGo: declaredMain, deployFile: declares("\t\tOpen: config.NewDataConfiguration,\n")},
			wantLevels: []string{LevelCore, LevelData},
		},
		{
			name: "Open a function literal that calls the data constructor",
			files: map[string]string{
				mainGo:     declaredMain,
				deployFile: declares("\t\tOpen: func(ctx context.Context) (*config.DataConfiguration, error) {\n\t\t\treturn config.NewDataConfiguration(ctx)\n\t\t},\n"),
			},
			wantLevels: []string{LevelCore, LevelData},
		},
		{
			name: "an Open written in place that builds two levels reads the higher",
			files: map[string]string{
				mainGo:     declaredMain,
				deployFile: declares("\t\tOpen: func(ctx context.Context) (*config.DataConfiguration, error) {\n\t\t\tdata, err := config.NewDataConfiguration(ctx)\n\t\t\tif err != nil {\n\t\t\t\treturn nil, err\n\t\t\t}\n\t\t\tif _, err := config.NewSiteConfiguration(ctx); err != nil {\n\t\t\t\treturn nil, err\n\t\t\t}\n\n\t\t\treturn data, nil\n\t\t},\n"),
			},
			wantLevels: []string{LevelCore, LevelData, LevelSite},
		},
		{
			name:       "Open the site constructor",
			files:      map[string]string{mainGo: declaredMain, deployFile: declares("\t\tOpen: config.NewSiteConfiguration,\n")},
			wantLevels: []string{LevelCore, LevelData, LevelSite},
		},
		{
			name: "the literal handed to Main in main.go itself, behind &, with a type argument",
			files: map[string]string{
				mainGo: "package main\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nfunc main() {\n\tdeployment.Main(&deployment.Command[*config.DataConfiguration]{\n\t\tOpen: config.NewDataConfiguration,\n\t})\n}\n",
			},
			wantLevels: []string{LevelCore, LevelData},
		},
		{
			name: "the library and the config package each imported under another name",
			files: map[string]string{
				mainGo:     "package main\n\nimport (\n\tlib \"github.com/impulseframework/impulse/deployment\"\n\n\tdep \"github.com/example/app/pkg/deploy\"\n)\n\nfunc main() {\n\tlib.Main(dep.Command())\n}\n",
				deployFile: "package deploy\n\nimport (\n\tlib \"github.com/impulseframework/impulse/deployment\"\n\n\tsettings \"github.com/example/app/pkg/config\"\n)\n\nfunc Command() *lib.Command[*settings.DataConfiguration] {\n\treturn &lib.Command[*settings.DataConfiguration]{\n\t\tOpen: settings.NewDataConfiguration,\n\t}\n}\n",
			},
			wantLevels: []string{LevelCore, LevelData},
		},
		{
			name: "a second literal in a test file of the package is not counted",
			files: map[string]string{
				mainGo:                      declaredMain,
				deployFile:                  declares("\t\tOpen: config.NewDataConfiguration,\n"),
				"pkg/deploy/deploy_test.go": "package deploy\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nvar _ = deployment.Command[*config.DataConfiguration]{Open: config.NewSiteConfiguration}\n",
			},
			wantLevels: []string{LevelCore, LevelData},
		},
		{
			name: "Main handed a variable is refused",
			files: map[string]string{
				mainGo:     "package main\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/deploy\"\n)\n\nfunc main() {\n\tc := deploy.Command()\n\tdeployment.Main(c)\n}\n",
				deployFile: declares("\t\tOpen: config.NewDataConfiguration,\n"),
			},
			wantErr: "cmd/deployment/migrate/main.go hands deployment.Main something bedrock cannot read the migrate command from: hand it the command a package of the application's own declares (deployment.Main(deploy.Command())), or a deployment.Command literal",
		},
		{
			name: "a package that holds no literal is refused",
			files: map[string]string{
				mainGo:     declaredMain,
				deployFile: "package deploy\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nfunc Command() *deployment.Command[*config.DataConfiguration] {\n\treturn nil\n}\n",
			},
			wantErr: "pkg/deploy holds 0 deployment.Command literals; bedrock reads the configuration levels the migrate command constructs from the Open of its one literal (Open: config.NewDataConfiguration)",
		},
		{
			name: "a package that holds two literals is refused",
			files: map[string]string{
				mainGo:                declaredMain,
				deployFile:            declares("\t\tOpen: config.NewDataConfiguration,\n"),
				"pkg/deploy/other.go": "package deploy\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nvar other = deployment.Command[*config.DataConfiguration]{Open: config.NewSiteConfiguration}\n",
			},
			wantErr: "pkg/deploy holds 2 deployment.Command literals; bedrock reads the configuration levels the migrate command constructs from the Open of its one literal (Open: config.NewDataConfiguration)",
		},
		{
			name:    "a literal that sets no Open is refused, whatever another field constructs",
			files:   map[string]string{mainGo: declaredMain, deployFile: declares(seeded)},
			wantErr: "pkg/deploy/deploy.go:10: the Open of the deployment.Command names no configuration level's constructor from github.com/example/app/pkg/config; bedrock reads the levels the migrate command constructs from it (Open: config.NewDataConfiguration)",
		},
		{
			name:       "a level another field of the command constructs is not read",
			files:      map[string]string{mainGo: declaredMain, deployFile: declares(seeded + "\t\tOpen: config.NewDataConfiguration,\n")},
			wantLevels: []string{LevelCore, LevelData},
		},
		{
			name:    "an Open that names a function of the package's own is refused",
			files:   map[string]string{mainGo: declaredMain, deployFile: declares("\t\tOpen: open,\n")},
			wantErr: "pkg/deploy/deploy.go:10: the Open of the deployment.Command names no configuration level's constructor from github.com/example/app/pkg/config; bedrock reads the levels the migrate command constructs from it (Open: config.NewDataConfiguration)",
		},
		{
			name: "a command of the application's own that constructs the data level in main.go is refused",
			files: map[string]string{
				mainGo: "package main\n\nimport (\n\t\"context\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nfunc main() {\n\t_, _ = config.NewDataConfiguration(context.Background())\n}\n",
			},
			wantErr: "cmd/deployment/migrate/main.go hands no command to the framework's deployment.Main: the migrate command is the framework's, and an application declares what it runs over; write main as deployment.Main(deploy.Command()) and declare the deployment.Command in pkg/deploy, as impulse new writes them",
		},
		{
			name: "a command of its own that imports the library for its functions and never calls Main is refused",
			files: map[string]string{
				mainGo: "package main\n\nimport (\n\t\"context\"\n\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n)\n\nfunc main() {\n\tctx := context.Background()\n\tdata, _ := config.NewDataConfiguration(ctx)\n\t_ = deployment.MigrateSchema(ctx, data.Settings())\n}\n",
			},
			wantErr: "cmd/deployment/migrate/main.go hands no command to the framework's deployment.Main: the migrate command is the framework's, and an application declares what it runs over; write main as deployment.Main(deploy.Command()) and declare the deployment.Command in pkg/deploy, as impulse new writes them",
		},
		{
			name:    "a main.go whose func main is empty is refused",
			files:   map[string]string{mainGo: "package main\n\nfunc main() {}\n"},
			wantErr: "cmd/deployment/migrate/main.go hands no command to the framework's deployment.Main: the migrate command is the framework's, and an application declares what it runs over; write main as deployment.Main(deploy.Command()) and declare the deployment.Command in pkg/deploy, as impulse new writes them",
		},
		{
			name: "a call of Main outside func main is not the program's, and is refused",
			files: map[string]string{
				mainGo:     "package main\n\nimport (\n\t\"context\"\n\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/pkg/config\"\n\t\"github.com/example/app/pkg/deploy\"\n)\n\nfunc main() {\n\t_, _ = config.NewSiteConfiguration(context.Background())\n}\n\nfunc framework() {\n\tdeployment.Main(deploy.Command())\n}\n",
				deployFile: declares("\t\tOpen: config.NewDataConfiguration,\n"),
			},
			wantErr: "cmd/deployment/migrate/main.go hands no command to the framework's deployment.Main: the migrate command is the framework's, and an application declares what it runs over; write main as deployment.Main(deploy.Command()) and declare the deployment.Command in pkg/deploy, as impulse new writes them",
		},
		{
			name: "a package whose import path climbs out of the application is refused",
			files: map[string]string{
				mainGo:                 "package main\n\nimport (\n\t\"github.com/impulseframework/impulse/deployment\"\n\n\t\"github.com/example/app/../outside\"\n)\n\nfunc main() {\n\tdeployment.Main(outside.Command())\n}\n",
				"../outside/deploy.go": declares("\t\tOpen: config.NewDataConfiguration,\n"),
			},
			wantErr: "cmd/deployment/migrate/main.go hands deployment.Main something bedrock cannot read the migrate command from: hand it the command a package of the application's own declares (deployment.Main(deploy.Command())), or a deployment.Command literal",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The application's root is a directory of its own, so a file can be written
			// beside it, outside the application.
			root := filepath.Join(t.TempDir(), "app")
			for rel, content := range tt.files {
				abs := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			goMod, err := modfile.Parse("go.mod", []byte("module "+module+"\n"), nil)
			if err != nil {
				t.Fatal(err)
			}
			a := &app.App{Root: root, GoMod: goMod, MainPackages: []string{migrateDir}}
			cfg := &config{levels: []Level{
				{Name: LevelCore, Constructor: "NewCoreConfiguration"},
				{Name: LevelData, Constructor: "NewDataConfiguration"},
				{Name: LevelSite, Constructor: "NewSiteConfiguration"},
			}}
			m := &Model{ConfigDir: "pkg/config"}
			got, err := m.migrateCommand(a, cfg)
			if tt.wantErr != "" {
				if err == nil || errors.Cause(err).Error() != tt.wantErr {
					t.Fatalf("migrateCommand() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("migrateCommand() error = %v", err)
			}
			want := Process{Name: migrateProcess, Dir: migrateDir, Main: migrateDir, Levels: tt.wantLevels}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("migrateCommand() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
