package devtool

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func helmTwoPhaseArgs(chart string, imageArgs []string) []string {
	prefix := []string{
		"upgrade", "--install", "hitkeep", chart,
		"--namespace", "smoke", "--wait", "--timeout", "5m",
	}
	prefix = append(prefix, imageArgs...)
	suffix := []string{
		"--set-string", "env.HITKEEP_JWT_SECRET=hitkeep-local-helm-smoke-secret",
		"--set-string", "env.HITKEEP_MAIL_DRIVER=log",
		"--set-string", "env.HITKEEP_SPAM_FILTER_AUTO_UPDATE=false",
	}
	var want []string
	for _, replicas := range []string{"0", "1"} {
		want = append(want, prefix...)
		want = append(want, "--set", "replicaCount="+replicas)
		want = append(want, suffix...)
	}
	return want
}

func TestHelmSmokeProtectsNamespaceAndClaimIdentity(t *testing.T) {
	raw, err := os.ReadFile("../scripts/helm-smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	command := strings.Join([]string{
		"set -eu",
		"namespace=smoke release=hitkeep pvc=data-hitkeep-0 namespace_uid= claim_identity= port_forward_pid=",
		"temp_dir=$1",
		shellFunction(t, script, "create_namespace"),
		shellFunction(t, script, "check_claim"),
		shellFunction(t, script, "cleanup"),
		`kubectl() {
  case "$*" in
    "create namespace "* ) echo namespace-a; return "$create_status" ;;
    "get namespace "* ) echo "$live" ;;
    *"get pvc "* ) echo "$claim" ;;
    "delete namespace "* ) echo deleted >> "$1.log" ;;
    *) exit 20 ;;
  esac
}`,
		`helm() { echo removed >> delete.log; }`,
		`create_status=1 live=namespace-a
if create_namespace; then exit 21; fi
cleanup
test ! -e delete.log
create_status=0
create_namespace
live=namespace-b
cleanup
test ! -e delete.log
claim=uid-a/volume-a
check_claim
check_claim
for claim in uid-a/volume-b uid-b/volume-a uid-a/ /volume-a; do
  if check_claim; then exit 22; fi
done
live=namespace-a
cleanup
test "$(cat delete.log)" = "$(printf 'removed\ndeleted')"`,
	}, "\n")
	cmd := exec.Command("bash", "-c", command, "smoke", t.TempDir())
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("smoke ownership checks failed: %v\n%s", err, output)
	}
}

func TestHelmSmokeDeployPassesCandidateChartDigestFlags(t *testing.T) {
	got := helmDeployArgs(t, "2.13.12", "registry.example/hitkeep@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "candidate.tgz")
	want := helmTwoPhaseArgs("candidate.tgz", []string{
		"--set-string", "image.repository=registry.example/hitkeep",
		"--set-string", "image.digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	})
	if !slices.Equal(got, want) {
		t.Fatalf("helm argv = %#v, want %#v", got, want)
	}
}

func TestHelmSmokeDeployPassesLegacyChartDigestCompatibleTag(t *testing.T) {
	got := helmDeployArgs(t, "2.12.0", "registry.example/hitkeep@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "legacy.tgz")
	want := helmTwoPhaseArgs("legacy.tgz", []string{
		"--set-string", "image.repository=registry.example/hitkeep@sha256",
		"--set-string", "image.tag=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	})
	if !slices.Equal(got, want) {
		t.Fatalf("helm argv = %#v, want %#v", got, want)
	}
	if slices.Contains(got, "image.digest=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb") {
		t.Fatal("legacy chart must receive image.tag, not unsupported image.digest")
	}
}

func TestHelmSmokeDeployReportsBoundedDiagnosticsOnFailure(t *testing.T) {
	raw, err := os.ReadFile("../scripts/helm-smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	command := strings.Join([]string{
		"release=hitkeep",
		"namespace=smoke",
		shellFunction(t, string(raw), "image_values"),
		shellFunction(t, string(raw), "helm_failure_diagnostics"),
		shellFunction(t, string(raw), "deploy"),
		"helm() { if [[ \"$1\" == show ]]; then printf 'version: 2.13.12\\n'; else return 23; fi; }",
		"kubectl() { printf 'kubectl %s\\n' \"$*\"; }",
		"deploy registry.example/hitkeep@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa candidate.tgz",
	}, "\n")
	output, err := exec.Command("bash", "-c", command).CombinedOutput()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("deploy error = %v, want Helm exit error; output:\n%s", err, output)
	}
	if exitErr.ExitCode() != 23 {
		t.Fatalf("deploy exit code = %d, want Helm failure 23; output:\n%s", exitErr.ExitCode(), output)
	}
	for _, required := range []string{
		"kubectl -n smoke get pod hitkeep-0 -o wide",
		"kubectl -n smoke get events --field-selector involvedObject.name=hitkeep-0",
		"kubectl -n smoke logs hitkeep-0 --tail=200",
	} {
		if !strings.Contains(string(output), required) {
			t.Fatalf("failure diagnostics missing %q; output:\n%s", required, output)
		}
	}
}

func TestHelmSmokeRejectsMutableImageReferences(t *testing.T) {
	raw, err := os.ReadFile("../scripts/helm-smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	command := strings.Join([]string{
		shellFunction(t, string(raw), "image_values"),
		"image_values registry.example/hitkeep:latest",
	}, "\n")
	if output, err := exec.Command("bash", "-c", command).CombinedOutput(); err == nil {
		t.Fatalf("mutable image reference was accepted: %s", output)
	}
}

func helmDeployArgs(t *testing.T, chartVersion, image, chart string) []string {
	t.Helper()
	raw, err := os.ReadFile("../scripts/helm-smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	command := strings.Join([]string{
		"release=hitkeep",
		"namespace=smoke",
		shellFunction(t, string(raw), "image_values"),
		shellFunction(t, string(raw), "deploy"),
		"helm() { if [[ \"$1\" == show ]]; then printf \"version: %s\\n\" \"$chart_version\"; else printf \"%s\\n\" \"$@\"; fi; }",
		"chart_version=" + chartVersion,
		"deploy " + image + " " + chart,
	}, "\n")
	output, err := exec.Command("bash", "-c", command).CombinedOutput()
	if err != nil {
		t.Fatalf("deploy shell execution failed: %v\n%s", err, output)
	}
	return strings.Split(strings.TrimSpace(string(output)), "\n")
}

func shellFunction(t *testing.T, script, name string) string {
	t.Helper()
	declaration := name + "() {\n"
	start := strings.Index(script, declaration)
	if start < 0 {
		t.Fatalf("%s is missing", name)
	}
	end := strings.Index(script[start:], "\n}\n\n")
	if end < 0 {
		t.Fatalf("%s is unterminated", name)
	}
	return script[start : start+end+3]
}
