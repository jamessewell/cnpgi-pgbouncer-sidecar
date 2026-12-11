package plugin

import (
	"encoding/json"
	"testing"

	"github.com/cloudnative-pg/cnpg-i/pkg/lifecycle"
	jsonpatch "github.com/evanphx/json-patch/v5"
	corev1 "k8s.io/api/core/v1"
)

const instance = `{
	"apiVersion":"v1","kind":"Pod",
	"metadata":{"name":"demo-1","labels":{"cnpg.io/podRole":"instance"}},
	"spec":{"containers":[{"name":"postgres","image":"postgres:17",
	"volumeMounts":[{"name":"pgdata","mountPath":"/var/lib/postgresql/data"}]}]}
}`

const cluster = `{"spec":{"plugins":[{"name":"` + Name + `","parameters":{"configSecret":"pool-config"}}]}}`

func TestEvaluateThenCreate(t *testing.T) {
	t.Setenv("PGBOUNCER_IMAGE", "example.com/custom-pgbouncer:1")
	req := &lifecycle.OperatorLifecycleRequest{
		OperationType:     &lifecycle.OperatorOperationType{Type: lifecycle.OperatorOperationType_TYPE_EVALUATE},
		ObjectDefinition:  []byte(instance),
		ClusterDefinition: []byte(cluster),
	}
	server := &Lifecycle{}
	res, err := server.LifecycleHook(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	patch, err := jsonpatch.DecodePatch(res.JsonPatch)
	if err != nil {
		t.Fatal(err)
	}
	patched, err := patch.Apply(req.ObjectDefinition)
	if err != nil {
		t.Fatal(err)
	}
	var pod corev1.Pod
	if err := json.Unmarshal(patched, &pod); err != nil {
		t.Fatal(err)
	}
	if len(pod.Spec.InitContainers) != 1 || len(pod.Spec.Volumes) != 1 {
		t.Fatalf("expected one sidecar and one new volume, got %+v", pod.Spec)
	}
	sidecar := pod.Spec.InitContainers[0]
	if sidecar.Name != containerName || sidecar.Image != "example.com/custom-pgbouncer:1" ||
		sidecar.RestartPolicy == nil || *sidecar.RestartPolicy != corev1.ContainerRestartPolicyAlways ||
		sidecar.Ports[0].ContainerPort != listenPort {
		t.Fatalf("unexpected sidecar: %+v", sidecar)
	}
	if len(sidecar.VolumeMounts) != 1 || sidecar.VolumeMounts[0].Name != configVolume || !sidecar.VolumeMounts[0].ReadOnly ||
		pod.Spec.Volumes[0].Secret == nil || pod.Spec.Volumes[0].Secret.SecretName != "pool-config" {
		t.Fatalf("expected only the read-only config Secret mount, got %+v", pod.Spec)
	}
	req.OperationType.Type = lifecycle.OperatorOperationType_TYPE_CREATE
	req.ObjectDefinition = patched
	res, err = server.LifecycleHook(t.Context(), req)
	if err != nil || (string(res.JsonPatch) != "[]" && len(res.JsonPatch) != 0) {
		t.Fatalf("expected an empty second patch, got %v, %v", res, err)
	}
}

func TestSkipJobPod(t *testing.T) {
	res, err := (&Lifecycle{}).LifecycleHook(t.Context(), &lifecycle.OperatorLifecycleRequest{
		OperationType: &lifecycle.OperatorOperationType{Type: lifecycle.OperatorOperationType_TYPE_EVALUATE},
		ObjectDefinition: []byte(`{"apiVersion":"v1","kind":"Pod","metadata":{"labels":{"cnpg.io/jobRole":"replica-recovery"}},
			"spec":{"containers":[{"name":"postgres"}]}}`),
	})
	if err != nil || len(res.JsonPatch) != 0 {
		t.Fatalf("expected no patch for recovery job pod, got %v, %v", res, err)
	}
}

func TestMissingConfigSecret(t *testing.T) {
	_, err := (&Lifecycle{}).LifecycleHook(t.Context(), &lifecycle.OperatorLifecycleRequest{
		OperationType:     &lifecycle.OperatorOperationType{Type: lifecycle.OperatorOperationType_TYPE_CREATE},
		ObjectDefinition:  []byte(instance),
		ClusterDefinition: []byte(`{"spec":{"plugins":[{"name":"` + Name + `"}]}}`),
	})
	if err == nil {
		t.Fatal("expected a missing configSecret error")
	}
}
