package plugin

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/cloudnative-pg/cnpg-i-machinery/pkg/pluginhelper/decoder"
	"github.com/cloudnative-pg/cnpg-i-machinery/pkg/pluginhelper/object"
	"github.com/cloudnative-pg/cnpg-i/pkg/lifecycle"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	containerName = "pgbouncer"
	configVolume  = "pgbouncer-config"
	configDir     = "/etc/pgbouncer-sidecar"
	listenPort    = 6432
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
	configSecret := ""
	for _, config := range cluster.Spec.Plugins {
		if config.Name == Name {
			configSecret = config.Parameters["configSecret"]
			break
		}
	}
	if problems := validation.IsDNS1123Subdomain(configSecret); len(problems) != 0 {
		return nil, fmt.Errorf("plugin %s requires parameters.configSecret to be a valid Secret name: %v", Name, problems)
	}

	original := pod.DeepCopy()
	if err := inject(&pod.Spec, configSecret); err != nil {
		return nil, err
	}
	response.JsonPatch, err = object.CreatePatch(pod, original)
	return response, err
}

func inject(spec *corev1.PodSpec, configSecret string) error {
	image := os.Getenv("PGBOUNCER_IMAGE")
	if image == "" {
		image = defaultImage
	}
	runAlways := corev1.ContainerRestartPolicyAlways
	no, yes := false, true
	container := corev1.Container{
		Name:          containerName,
		Image:         image,
		Command:       []string{"/usr/bin/pgbouncer"},
		Args:          []string{configDir + "/pgbouncer.ini"},
		RestartPolicy: &runAlways,
		Ports:         []corev1.ContainerPort{{Name: containerName, ContainerPort: listenPort, Protocol: corev1.ProtocolTCP}},
		VolumeMounts:  []corev1.VolumeMount{{Name: configVolume, MountPath: configDir, ReadOnly: true}},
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
	mode := int32(0440)
	volume := corev1.Volume{
		Name: configVolume,
		VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: configSecret, DefaultMode: &mode,
		}},
	}

	if slices.ContainsFunc(spec.Containers, func(c corev1.Container) bool { return c.Name == containerName }) {
		return fmt.Errorf("container %q already exists in instance pod", containerName)
	}
	sidecarIndex := slices.IndexFunc(spec.InitContainers, func(c corev1.Container) bool { return c.Name == containerName })
	volumeIndex := slices.IndexFunc(spec.Volumes, func(v corev1.Volume) bool { return v.Name == configVolume })
	if sidecarIndex >= 0 || volumeIndex >= 0 {
		if sidecarIndex >= 0 && volumeIndex >= 0 &&
			spec.Volumes[volumeIndex].Secret != nil && spec.Volumes[volumeIndex].Secret.SecretName == configSecret &&
			slices.Equal(spec.InitContainers[sidecarIndex].Command, container.Command) &&
			slices.Equal(spec.InitContainers[sidecarIndex].Args, container.Args) &&
			spec.InitContainers[sidecarIndex].RestartPolicy != nil &&
			*spec.InitContainers[sidecarIndex].RestartPolicy == runAlways {
			return nil
		}
		return fmt.Errorf("instance pod already uses the %q container or %q volume", containerName, configVolume)
	}
	spec.InitContainers = append(spec.InitContainers, container)
	spec.Volumes = append(spec.Volumes, volume)
	return nil
}
