// migratecommand.go reads the migrate command an application declares: a main.go at
// cmd/deployment/migrate that hands the framework's deployment.Main the
// deployment.Command a package of the application's own declares, whose Open names the
// configuration levels the command constructs. A migrate command that is a program of the
// application's own, one that hands no command to deployment.Main, is refused.

package derive

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
)

const (
	// deploymentPath is the framework's deployment library, whose Main runs the migrate
	// command an application declares.
	deploymentPath = "github.com/impulseframework/impulse/deployment"
	// deploymentMain is the library's function a declared migrate command's main.go
	// calls with the command.
	deploymentMain = "Main"
	// commandType is the library's literal the declared command is read from.
	commandType = "Command"
	// commandOpen is the literal's key that opens the application's data level: the
	// levels the command constructs are read from it.
	commandOpen = "Open"
)

// migrateCommand reads the migrate command for the levels it constructs, from the Open of
// the deployment.Command its main.go hands the framework's deployment.Main.
func (m *Model) migrateCommand(a *app.App, cfg *config) (Process, error) {
	rel := path.Join(migrateDir, mainFile)
	src, err := os.ReadFile(a.Abs(rel))
	if err != nil {
		return Process{}, errors.Wrapf(err, "os.ReadFile(): %s", rel)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return Process{}, errors.Wrap(err, "parser.ParseFile()")
	}
	call := deploymentMainCall(f)
	if call == nil {
		return Process{}, errors.Newf("%s hands no command to the framework's %s.%s: the migrate command is the framework's, and an application declares what it runs over; write main as deployment.Main(deploy.Command()) and declare the %s.%s in pkg/deploy, as impulse new writes them", rel, path.Base(deploymentPath), deploymentMain, path.Base(deploymentPath), commandType)
	}
	command, err := commandLiteral(a, rel, fset, f, call)
	if err != nil {
		return Process{}, err
	}
	configPath := a.GoMod.Module.Mod.Path + "/" + m.ConfigDir
	highest := openLevel(command.lit, importName(command.file, configPath), cfg)
	if highest < 0 {
		return Process{}, errors.Newf("%s:%d: the %s of the %s.%s names no configuration level's constructor from %s; bedrock reads the levels the migrate command constructs from it (Open: config.NewDataConfiguration)", command.rel, command.fset.Position(command.lit.Pos()).Line, commandOpen, path.Base(deploymentPath), commandType, configPath)
	}
	p := Process{Name: migrateProcess, Dir: migrateDir, Main: migrateDir}
	for _, level := range cfg.levels[:highest+1] {
		p.Levels = append(p.Levels, level.Name)
	}

	return p, nil
}

// declaredCommand is the deployment.Command literal a declared migrate command is read
// from, with the file that holds it.
type declaredCommand struct {
	rel  string
	fset *token.FileSet
	file *ast.File
	lit  *ast.CompositeLit
}

// commandLiteral finds the literal the call of deployment.Main is handed: the literal
// itself, behind & or not, or the one literal of the application's own package whose
// function, called with no arguments, is the argument.
func commandLiteral(a *app.App, rel string, fset *token.FileSet, f *ast.File, call *ast.CallExpr) (declaredCommand, error) {
	if len(call.Args) != 1 {
		return declaredCommand{}, unreadArgument(rel)
	}
	arg := call.Args[0]
	if unary, ok := arg.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		arg = unary.X
	}
	if lit, ok := arg.(*ast.CompositeLit); ok && isCommandType(lit.Type, importName(f, deploymentPath)) {
		return declaredCommand{rel: rel, fset: fset, file: f, lit: lit}, nil
	}
	dir, ok := calledPackageDir(a, f, arg)
	if !ok {
		return declaredCommand{}, unreadArgument(rel)
	}

	return packageCommandLiteral(a, dir)
}

// unreadArgument refuses a call of deployment.Main whose argument is neither a
// deployment.Command literal nor a call into a package of the application's own.
func unreadArgument(rel string) error {
	return errors.Newf("%s hands %s.%s something bedrock cannot read the migrate command from: hand it the command a package of the application's own declares (deployment.Main(deploy.Command())), or a %s.%s literal", rel, path.Base(deploymentPath), deploymentMain, path.Base(deploymentPath), commandType)
}

// calledPackageDir returns the root-relative directory of the application's own package
// whose function the expression calls with no arguments, through the file's import of it:
// an import path under the module's that names a directory inside the application.
func calledPackageDir(a *app.App, f *ast.File, expr ast.Expr) (string, bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		local := path.Base(p)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == pkg.Name {
			dir, own := a.ModuleDir(p)

			return dir, own && fs.ValidPath(dir)
		}
	}

	return "", false
}

// packageCommandLiteral reads the package's one deployment.Command literal, tests left
// out. The package is read inside the application alone (an os.Root), since its directory
// comes from an import path main.go names.
func packageCommandLiteral(a *app.App, dir string) (declaredCommand, error) {
	root, err := os.OpenRoot(a.Root)
	if err != nil {
		return declaredCommand{}, errors.Wrap(err, "os.OpenRoot()")
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return declaredCommand{}, errors.Wrapf(err, "fs.ReadDir(): %s", dir)
	}
	var found []declaredCommand
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		rel := path.Join(dir, name)
		src, err := root.ReadFile(filepath.FromSlash(rel))
		if err != nil {
			return declaredCommand{}, errors.Wrapf(err, "os.Root.ReadFile(): %s", rel)
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			return declaredCommand{}, errors.Wrap(err, "parser.ParseFile()")
		}
		for _, lit := range commandLiterals(f) {
			found = append(found, declaredCommand{rel: rel, fset: fset, file: f, lit: lit})
		}
	}
	if len(found) != 1 {
		return declaredCommand{}, errors.Newf("%s holds %d %s.%s literals; bedrock reads the configuration levels the migrate command constructs from the %s of its one literal (Open: config.NewDataConfiguration)", dir, len(found), path.Base(deploymentPath), commandType, commandOpen)
	}

	return found[0], nil
}

// commandLiterals are the file's composite literals of the library's Command type, through
// whatever name the file imports the library under.
func commandLiterals(f *ast.File) []*ast.CompositeLit {
	local := importName(f, deploymentPath)
	if local == "" {
		return nil
	}
	var found []*ast.CompositeLit
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok && isCommandType(lit.Type, local) {
			found = append(found, lit)
		}

		return true
	})

	return found
}

// isCommandType reports a literal's type written as the library's Command, with or
// without its type argument, qualified by the name the file imports the library as.
func isCommandType(expr ast.Expr, local string) bool {
	if local == "" {
		return false
	}
	if index, ok := expr.(*ast.IndexExpr); ok {
		expr = index.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != commandType {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)

	return ok && pkg.Name == local
}

// deploymentMainCall returns the call of the library's Main in the file's func main,
// through whatever name the file imports the library under, or nil. A call in another
// function is not read: func main is what the program runs.
func deploymentMainCall(f *ast.File) *ast.CallExpr {
	local := importName(f, deploymentPath)
	if local == "" {
		return nil
	}
	var found *ast.CallExpr
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "main" || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if found != nil {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fun := call.Fun
			if index, ok := fun.(*ast.IndexExpr); ok {
				fun = index.X
			}
			if sel, ok := fun.(*ast.SelectorExpr); ok && sel.Sel.Name == deploymentMain {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == local {
					found = call
				}
			}

			return true
		})
	}

	return found
}

// openLevel returns the index of the highest level whose constructor the literal's Open
// names through the config package's name in the literal's file, as the value itself or
// anywhere inside a function literal there; -1 when it names none.
func openLevel(lit *ast.CompositeLit, local string, cfg *config) int {
	highest := -1
	if local == "" {
		return highest
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != commandOpen {
			continue
		}
		var named []*ast.SelectorExpr
		switch value := kv.Value.(type) {
		case *ast.SelectorExpr:
			named = append(named, value)
		case *ast.FuncLit:
			ast.Inspect(value, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					named = append(named, sel)
				}

				return true
			})
		}
		for _, sel := range named {
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != local {
				continue
			}
			for i, level := range cfg.levels {
				if sel.Sel.Name == level.Constructor && i > highest {
					highest = i
				}
			}
		}
	}

	return highest
}
