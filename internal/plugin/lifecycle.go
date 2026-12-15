package plugin

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/cloudnative-pg/cnpg-i-machinery/pkg/pluginhelper/decoder"
	"github.com/cloudnative-pg/cnpg-i-machinery/pkg/pluginhelper/object"
	"github.com/cloudnative-pg/cnpg-i/pkg/lifecycle"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	containerName = "pgbouncer"
	configVolume  = "pgbouncer-config"
	configDir     = "/etc/pgbouncer-sidecar"
	listenPort    = 6432
	managerImage  = "pgbouncer-sidecar-manager:dev"
	defaultImage  = "ghcr.io/cloudnative-pg/pgbouncer:1.26.1-202611121015-trixie@sha256:6c91fd7383b8b098bc0c3b71dba4e98bd568c0d301b9fc66027fbc23259c6a7d"
)

type Lifecycle struct {
	lifecycle.UnimplementedOperatorLifecycleServer
}

func (*Lifecycle) GetCapabilities(context.Context, *lifecycle.OperatorLifecycleCapabilitiesRequest) (*lifecycle.OperatorLifecycleCapabilitiesResponse, error) {
	return &lifecycle.OperatorLifecycleCapabilitiesResponse{
		LifecycleCapabilities: []*lifecycle.OperatorLifecycleCapabilities{{
			Kind: "Pod",
			OperationTypes: []*lifecycle.OperatorOperationType{
				{Type: lifecycle.OperatorOperationType_TYPE_EVALUATE},
				{Type: lifecycle.OperatorOperationType_TYPE_CREATE},
			},
		}},
	}, nil
}

func (*Lifecycle) LifecycleHook(_ context.Context, req *lifecycle.OperatorLifecycleRequest) (*lifecycle.OperatorLifecycleResponse, error) {
	response := &lifecycle.OperatorLifecycleResponse{}
	switch req.GetOperationType().GetType() {
	case lifecycle.OperatorOperationType_TYPE_EVALUATE, lifecycle.OperatorOperationType_TYPE_CREATE:
	default:
		return response, nil
	}

	pod, err := decoder.DecodePodJSON(req.GetObjectDefinition())
	if err != nil {
		return nil, err
	}
	if pod.Labels["cnpg.io/podRole"] != "instance" {
		return response, nil
	}

	cluster, err := decoder.DecodeClusterLenient(req.GetClusterDefinition())
	if err != nil {
		return nil, err
	}
	var configSecret, poolerName string
	for _, config := range cluster.Spec.Plugins {
		if config.Name == Name {
			configSecret = config.Parameters["configSecret"]
			poolerName = config.Parameters["poolerName"]
			break
		}
	}
	if (configSecret == "") == (poolerName == "") {
		return nil, fmt.Errorf("plugin %s requires exactly one of parameters.poolerName and parameters.configSecret", Name)
	}
	for key, value := range map[string]string{"configSecret": configSecret, "poolerName": poolerName} {
		if value != "" && len(validation.IsDNS1123Subdomain(value)) > 0 {
			return nil, fmt.Errorf("invalid Kubernetes name for parameters.%s", key)
		}
	}

	original := pod.DeepCopy()
	if err := inject(&pod.Spec, cluster.Name, configSecret, poolerName); err != nil {
		return nil, err
	}
	response.JsonPatch, err = object.CreatePatch(pod, original)
	return response, err
}

func inject(spec *corev1.PodSpec, clusterName, configSecret, poolerName string) error {
	runAlways := corev1.ContainerRestartPolicyAlways
	no, yes := false, true
	container := corev1.Container{
		Name:          containerName,
		RestartPolicy: &runAlways,
		Ports:         []corev1.ContainerPort{{Name: containerName, ContainerPort: listenPort, Protocol: corev1.ProtocolTCP}},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt(listenPort)}},
			PeriodSeconds: 5,
		},
		Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("25m"), corev1.ResourceMemory: resource.MustParse("32Mi"),
		}},
		SecurityContext: &corev1.SecurityContext{
			RunAsNonRoot:             &yes,
			AllowPrivilegeEscalation: &no,
			ReadOnlyRootFilesystem:   &yes,
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
	}
	volume := corev1.Volume{Name: configVolume}
	if poolerName != "" {
		volume.EmptyDir = &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory}
		configureManager(&container, clusterName, poolerName)
	} else {
		mode := int32(0440)
		volume.Secret = &corev1.SecretVolumeSource{SecretName: configSecret, DefaultMode: &mode}
		container.Image = os.Getenv("PGBOUNCER_IMAGE")
		if container.Image == "" {
			container.Image = defaultImage
		}
		container.Command = []string{"/usr/bin/pgbouncer"}
		container.Args = []string{configDir + "/pgbouncer.ini"}
		container.VolumeMounts = []corev1.VolumeMount{{Name: configVolume, MountPath: configDir, ReadOnly: true}}
	}

	if slices.ContainsFunc(spec.Containers, func(c corev1.Container) bool { return c.Name == containerName }) {
		return fmt.Errorf("container %q already exists in instance pod", containerName)
	}
	sidecarIndex := slices.IndexFunc(spec.InitContainers, func(c corev1.Container) bool { return c.Name == containerName })
	volumeIndex := slices.IndexFunc(spec.Volumes, func(v corev1.Volume) bool { return v.Name == configVolume })
	if sidecarIndex >= 0 || volumeIndex >= 0 {
		if sidecarIndex >= 0 && volumeIndex >= 0 &&
			equality.Semantic.DeepEqual(spec.Volumes[volumeIndex], volume) &&
			equality.Semantic.DeepEqual(spec.InitContainers[sidecarIndex], container) {
			return nil
		}
		return fmt.Errorf("instance pod already uses the %q container or %q volume", containerName, configVolume)
	}
	spec.InitContainers = append(spec.InitContainers, container)
	spec.Volumes = append(spec.Volumes, volume)
	return nil
}

func configureManager(container *corev1.Container, clusterName, poolerName string) {
	// Use a private /controller. The postgres container has its own manager,
	// sockets and certificates at the same path on a different volume.
	container.VolumeMounts = []corev1.VolumeMount{{Name: configVolume, MountPath: "/controller"}}
	container.Image = os.Getenv("PGBOUNCER_MANAGER_IMAGE")
	if container.Image == "" {
		container.Image = managerImage
	}
	container.Command = []string{"/manager", "pgbouncer", "run"}
	container.Args = []string{"--pooler-name", poolerName}
	container.Env = []corev1.EnvVar{
		{Name: "CLUSTER_NAME", Value: clusterName},
		{Name: "NAMESPACE", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"}}},
		{Name: "PGHOST", Value: "/controller/run"},
		{Name: "PGPORT", Value: strconv.Itoa(listenPort)},
		{Name: "PGUSER", Value: "pgbouncer"},
		{Name: "PGDATABASE", Value: "pgbouncer"},
	}
	container.Ports = append(container.Ports, corev1.ContainerPort{Name: "pooler-metrics", ContainerPort: 9127, Protocol: corev1.ProtocolTCP})
	// Match the CNPG pooler image for peer auth on the admin socket.
	uid, gid := int64(998), int64(996)
	container.SecurityContext.RunAsUser = &uid
	container.SecurityContext.RunAsGroup = &gid
	container.Resources.Requests[corev1.ResourceMemory] = resource.MustParse("64Mi")
}
