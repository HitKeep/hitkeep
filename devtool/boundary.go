package devtool

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

const productionCommandPackage = "./cmd/hitkeep"

func isDeveloperPackage(packageName string) bool {
	return inPackageTree(packageName, "hitkeep/devtool")
}

func inPackageTree(name, root string) bool {
	return name == root || strings.HasPrefix(name, root+"/")
}

// ValidateProductionBoundary checks the packages reachable from each production
// entry point. Both variants share go.mod, including hosted-only dependencies.
func (a *App) ValidateProductionBoundary(ctx context.Context) error {
	for _, variant := range CatalogSnapshot().Variants {
		arguments := []string{"list", "-deps", goTrimpathFlag, "-tags", strings.Join(variant.BuildTags, ","), productionCommandPackage}
		command := exec.CommandContext(ctx, a.commandExecutable("go"), arguments...) //nolint:gosec // The executable and arguments come from closed catalogs.
		command.Dir = a.workspace.Root
		command.Env = a.commandEnvironment(nil)
		lease, err := a.leaseCommandCache(command)
		if err != nil {
			return err
		}
		output, err := command.CombinedOutput()
		_ = lease.Close()
		if err != nil {
			return fmt.Errorf("inspect %s production dependencies: %w: %s", variant.ID, err, boundedCommandOutput(output))
		}
		if err := checkProductionDependencies(variant.ID, string(output)); err != nil {
			return err
		}
	}
	return nil
}

func checkProductionDependencies(variantID, dependencies string) error {
	for dependency := range strings.Lines(dependencies) {
		dependency = strings.TrimSpace(dependency)
		if isDeveloperPackage(dependency) {
			return fmt.Errorf("production variant %s depends on developer-only package %s", variantID, dependency)
		}
		// The cloud registration stub is shared. Stripe and the DPA renderer are not.
		if variantID == "self-hosted" && (inPackageTree(dependency, "github.com/stripe/stripe-go") || inPackageTree(dependency, "codeberg.org/go-pdf/fpdf")) {
			return fmt.Errorf("production variant %s depends on hosted-only package %s", variantID, dependency)
		}
	}
	return nil
}

func boundedCommandOutput(output []byte) string {
	const limit = 4096
	value := redactError(strings.TrimSpace(string(output)))
	if len(value) > limit {
		value = value[len(value)-limit:]
	}
	return value
}
