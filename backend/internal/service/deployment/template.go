package deployment

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"path"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	Required     = "required"
	Preferred    = "preferred"
	templateKey  = "crater.raids.io/logical-template"
	startScript  = "/crater-start.sh"
	scriptVolume = "start-bash-script-volume"
	scriptMode   = 0755
	shmVolume    = "crater-dshm"
	shmPath      = "/dev/shm"
	appName      = "service"
	imageMode    = "image"
	customMode   = "custom"
	maxPort      = 65535
)

type EnvPair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
type Probe struct {
	InitialDelaySeconds int32  `json:"initialDelaySeconds,omitempty"`
	PeriodSeconds       *int32 `json:"periodSeconds,omitempty"`
	TimeoutSeconds      *int32 `json:"timeoutSeconds,omitempty"`
	FailureThreshold    *int32 `json:"failureThreshold,omitempty"`
	SuccessThreshold    *int32 `json:"successThreshold,omitempty"`
	Type                string `json:"type" enums:"HTTPGet,TCPSocket"`
	Path                string `json:"path,omitempty"`
	Port                int32  `json:"port"`
}
type Logical struct {
	ShmSize                       string             `json:"shmSize,omitempty"`
	TerminationGracePeriodSeconds *int64             `json:"terminationGracePeriodSeconds,omitempty"`
	VolumeMounts                  []util.VolumeMount `json:"volumeMounts,omitempty"`
	CommandMode                   string             `json:"commandMode,omitempty" enums:"image,custom"`
	UseCraterStartScript          bool               `json:"useCraterStartScript,omitempty"`
	Readiness                     *Probe             `json:"readinessProbe,omitempty"`
	Liveness                      *Probe             `json:"livenessProbe,omitempty"`
	Startup                       *Probe             `json:"startupProbe,omitempty"`
	HA                            string             `json:"haMode,omitempty" enums:"preferred,required"`
	Archs                         []string           `json:"archs,omitempty"`
}
type Template struct {
	Logical
	Image        string            `json:"image"`
	Command      []string          `json:"command,omitempty"`
	Args         []string          `json:"args,omitempty"`
	Env          []EnvPair         `json:"env,omitempty"`
	Resources    map[string]string `json:"resources"`
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
}

func invalid(msg string) error  { return bizerr.BadRequest.ParameterError.New(msg) }
func conflict(msg string) error { return bizerr.Conflict.ResourceStatusError.New(msg) }

func validTiming(p *Probe) bool {
	return p.InitialDelaySeconds >= 0 && ptr.Deref(p.PeriodSeconds, 1) >= 1 && ptr.Deref(p.TimeoutSeconds, 1) >= 1 &&
		ptr.Deref(p.FailureThreshold, 1) >= 1 && ptr.Deref(p.SuccessThreshold, 1) >= 1
}

func buildProbe(p *Probe) (*v1.Probe, error) {
	if p == nil {
		return nil, nil
	}
	if p.Port < 1 || p.Port > maxPort {
		return nil, invalid("Probe port must be between 1 and 65535")
	}
	if !validTiming(p) {
		return nil, invalid("Use a non-negative delay and positive probe intervals and thresholds")
	}
	probe := &v1.Probe{InitialDelaySeconds: p.InitialDelaySeconds, PeriodSeconds: ptr.Deref(p.PeriodSeconds, 0),
		TimeoutSeconds: ptr.Deref(p.TimeoutSeconds, 0), FailureThreshold: ptr.Deref(p.FailureThreshold, 0),
		SuccessThreshold: ptr.Deref(p.SuccessThreshold, 0)}
	port := intstr.FromInt32(p.Port)
	switch p.Type {
	case "HTTPGet":
		u, err := url.ParseRequestURI(p.Path)
		if err != nil || u.Host != "" || !strings.HasPrefix(p.Path, "/") || strings.HasPrefix(p.Path, "//") {
			return nil, invalid("Use an absolute HTTP probe path without a host")
		}
		probe.HTTPGet = &v1.HTTPGetAction{Path: p.Path, Port: port}
	case "TCPSocket":
		if p.Path != "" {
			return nil, invalid("TCP probes accept only a port")
		}
		probe.TCPSocket = &v1.TCPSocketAction{Port: port}
	default:
		return nil, invalid("Choose an HTTPGet or TCPSocket probe")
	}
	return probe, nil
}

func resources(values map[string]string) (v1.ResourceRequirements, error) {
	list := v1.ResourceList{}
	for k, raw := range values {
		q, err := resource.ParseQuantity(raw)
		if err != nil || q.Sign() <= 0 || len(validation.IsQualifiedName(k)) > 0 {
			return v1.ResourceRequirements{}, invalid("Use valid resource names and positive quantities")
		}
		list[v1.ResourceName(k)] = q
	}
	if list.Cpu().IsZero() || list.Memory().IsZero() {
		return v1.ResourceRequirements{}, invalid("Specify CPU and memory requests")
	}
	return v1.ResourceRequirements{Requests: list, Limits: list.DeepCopy()}, nil
}

func containerFor(t *Template) (v1.Container, error) {
	c := v1.Container{Name: appName, Image: t.Image}
	if strings.TrimSpace(c.Image) == "" {
		return c, invalid("An image is required")
	}
	if t.CommandMode == "" {
		t.CommandMode = imageMode
	}
	switch t.CommandMode {
	case imageMode:
		if len(t.Command) > 0 || len(t.Args) > 0 {
			return c, invalid("Select custom command mode to set command or arguments")
		}
	case customMode:
		if len(t.Command) == 0 {
			return c, invalid("Specify the custom command")
		}
		c.Command, c.Args = t.Command, t.Args
	default:
		return c, invalid("Unknown command mode")
	}
	if t.UseCraterStartScript {
		c.Args = append(append([]string{}, c.Command...), c.Args...)
		c.Command = []string{startScript}
	}
	seen := map[string]bool{}
	for _, pair := range t.Env {
		if len(validation.IsEnvVarName(pair.Name)) != 0 || seen[pair.Name] {
			return c, invalid("Use valid, unique environment variable names")
		}
		seen[pair.Name] = true
		c.Env = append(c.Env, v1.EnvVar{Name: pair.Name, Value: pair.Value})
	}
	var err error
	if c.Resources, err = resources(t.Resources); err != nil {
		return c, err
	}
	err = setProbes(&c, t)
	return c, err
}

func setProbes(c *v1.Container, t *Template) error {
	var err error
	if c.ReadinessProbe, err = buildProbe(t.Readiness); err != nil {
		return err
	}
	if c.LivenessProbe, err = buildProbe(t.Liveness); err != nil {
		return err
	}
	c.StartupProbe, err = buildProbe(t.Startup)
	for _, probe := range []*v1.Probe{c.LivenessProbe, c.StartupProbe} {
		if probe != nil && probe.SuccessThreshold > 1 {
			return invalid("Only readiness probes support a success threshold above one")
		}
	}
	return err
}

func schedule(spec *v1.PodSpec, t *Template, id string) error {
	spec.NodeSelector = maps.Clone(t.NodeSelector)
	if len(t.Archs) == 1 {
		switch t.Archs[0] {
		case "amd64", "arm64":
			if spec.NodeSelector == nil {
				spec.NodeSelector = map[string]string{}
			}
			spec.NodeSelector[v1.LabelArchStable] = t.Archs[0]
		}
	}
	term := v1.PodAffinityTerm{TopologyKey: v1.LabelHostname,
		LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{workload.Instance: id}}}
	anti := &v1.PodAntiAffinity{}
	switch t.HA {
	case Required:
		anti.RequiredDuringSchedulingIgnoredDuringExecution = []v1.PodAffinityTerm{term}
	case Preferred, "":
		t.HA = Preferred
		anti.PreferredDuringSchedulingIgnoredDuringExecution = []v1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: term}}
	default:
		return invalid("Choose preferred or required anti-affinity")
	}
	spec.Affinity = &v1.Affinity{PodAntiAffinity: anti}
	return nil
}

// Both new submissions and historical revisions must pass the same checks.
func sharedMemory(l *Logical, c *v1.Container) (*resource.Quantity, error) {
	if len(l.VolumeMounts) > 0 {
		pvc := config.GetConfig().Storage.PVC
		// When read-only mounts have their own PVC, the final name depends
		// on access rights and must be checked again after authorization.
		if pvc.ReadWriteMany == shmVolume && ptr.Deref(pvc.ReadOnlyMany, shmVolume) == shmVolume {
			return nil, invalid("The crater-dshm volume name is reserved")
		}
	}
	for _, m := range l.VolumeMounts {
		p := path.Clean(m.MountPath)
		if p == "/" || p == shmPath || strings.HasPrefix(p, shmPath+"/") || strings.HasPrefix(shmPath, p+"/") {
			return nil, invalid("Mount paths must not overlap /dev/shm")
		}
	}
	if l.ShmSize == "" {
		return nil, nil
	}
	q, err := resource.ParseQuantity(l.ShmSize)
	if err != nil || q.Sign() <= 0 || q.Cmp(*c.Resources.Limits.Memory()) > 0 {
		return nil, invalid("shmSize must be positive and cannot exceed the memory limit")
	}
	l.ShmSize = q.String()
	return &q, nil
}

func BuildTemplate(t *Template, labels map[string]string) (v1.PodTemplateSpec, error) {
	var out v1.PodTemplateSpec
	c, err := containerFor(t)
	if err != nil {
		return out, err
	}
	out.Spec = v1.PodSpec{Containers: []v1.Container{c}, RestartPolicy: v1.RestartPolicyAlways,
		AutomountServiceAccountToken: ptr.To(false), SchedulerName: "volcano"}
	if secret := strings.TrimSpace(config.GetConfig().Secrets.ImagePullSecretName); secret != "" {
		out.Spec.ImagePullSecrets = []v1.LocalObjectReference{{Name: secret}}
	}
	if ptr.Deref(t.TerminationGracePeriodSeconds, 0) < 0 {
		return out, invalid("Use a non-negative termination grace period")
	}
	out.Spec.TerminationGracePeriodSeconds = t.TerminationGracePeriodSeconds
	if err := schedule(&out.Spec, t, labels[workload.Instance]); err != nil {
		return out, err
	}
	if _, err := sharedMemory(&t.Logical, &c); err != nil {
		return out, err
	}
	raw, err := json.Marshal(t.Logical)
	if err != nil {
		return out, err
	}
	out.Labels = maps.Clone(labels)
	out.Annotations = map[string]string{templateKey: string(raw), scheduling.QueueNameAnnotationKey: labels[workload.Queue]}
	return out, nil
}

func metadata(t *v1.PodTemplateSpec) (Logical, error) {
	var l Logical
	if err := json.Unmarshal([]byte(t.Annotations[templateKey]), &l); err != nil {
		return l, conflict("The revision has no valid logical template")
	}
	return l, nil
}

func datasetAllowed(ctx context.Context, token util.JWTMessage, id uint) error {
	db := query.Q.DB().WithContext(ctx)
	var user, account int64
	if err := db.Model(&model.UserDataset{}).Where("user_id = ? AND dataset_id = ?", token.UserID, id).Count(&user).Error; err != nil {
		return err
	}
	if err := db.Model(&model.AccountDataset{}).Where("account_id = ? AND dataset_id = ?", token.AccountID,
		id).Count(&account).Error; err != nil {
		return err
	}
	if user == 0 && account == 0 {
		return bizerr.Forbidden.PermissionDenied.New("The dataset is not shared with this account")
	}
	return nil
}

func invalidFileMount(m util.VolumeMount) bool {
	root, _, _ := strings.Cut(m.SubPath, "/")
	return (root != "public" && root != "account" && root != "user") || path.Clean(m.SubPath) != m.SubPath ||
		strings.ContainsAny(m.SubPath, "\\\x00") || m.DatasetID != 0
}
func resolveMount(ctx context.Context, t util.JWTMessage, m util.VolumeMount) (v1.VolumeMount, error) {
	var empty v1.VolumeMount
	if !path.IsAbs(m.MountPath) || path.Clean(m.MountPath) != m.MountPath || m.MountPath == "/" ||
		strings.ContainsAny(m.MountPath, "\\\x00") || m.MountPath == startScript {
		return empty, invalid("Use a clean, absolute container mount path")
	}
	switch m.Type {
	case util.DataType:
		if m.DatasetID == 0 || m.SubPath != "" {
			return empty, invalid("Choose a dataset by ID")
		}
		if err := datasetAllowed(ctx, t, m.DatasetID); err != nil {
			return empty, err
		}
	case util.FileType:
		if invalidFileMount(m) {
			return empty, invalid("Choose a path in public, account or user storage")
		}
	default:
		return empty, invalid("Unknown volume type")
	}
	mount, err := util.ResolveVolumeMount(ctx, t, m, util.Task)
	if err != nil {
		return empty, bizerr.Forbidden.PermissionDenied.Wrap(err, "The requested volume is unavailable for this account")
	}
	return mount, nil
}

func authorizeMounts(ctx context.Context, t util.JWTMessage, template *v1.PodTemplateSpec) error {
	l, err := metadata(template)
	if err != nil {
		return err
	}
	spec := &template.Spec
	if len(spec.Containers) != 1 {
		return conflict("Invalid service container count")
	}
	if secret := strings.TrimSpace(config.GetConfig().Secrets.ImagePullSecretName); secret != "" {
		spec.ImagePullSecrets = []v1.LocalObjectReference{{Name: secret}}
	} else {
		spec.ImagePullSecrets = nil
	}
	if t.AccountID != 0 && t.AccountID != model.DefaultAccountID && t.AccountName != "" {
		spec.Tolerations = []v1.Toleration{{
			Key:      "crater.raids.io/account",
			Operator: v1.TolerationOpEqual,
			Value:    t.AccountName,
			Effect:   v1.TaintEffectNoSchedule,
		}}
	} else {
		spec.Tolerations = nil
	}
	c := &spec.Containers[0]
	size, err := sharedMemory(&l, c)
	if err != nil {
		return err
	}
	spec.Volumes = nil
	c.VolumeMounts = nil
	claims, paths := map[string]bool{}, map[string]bool{}
	for _, m := range l.VolumeMounts {
		mount, err := resolveMount(ctx, t, m)
		if err != nil {
			return err
		}
		if mount.Name == shmVolume {
			return invalid("The crater-dshm volume name is reserved")
		}
		if paths[mount.MountPath] {
			return invalid("Mount paths must be unique")
		}
		paths[mount.MountPath] = true
		if !claims[mount.Name] {
			claims[mount.Name] = true
			spec.Volumes = append(spec.Volumes, util.CreateVolume(mount.Name))
		}
		c.VolumeMounts = append(c.VolumeMounts, mount)
	}
	if size != nil {
		spec.Volumes = append(spec.Volumes, v1.Volume{Name: shmVolume, VolumeSource: v1.VolumeSource{
			EmptyDir: &v1.EmptyDirVolumeSource{Medium: v1.StorageMediumMemory, SizeLimit: size},
		}})
		c.VolumeMounts = append(c.VolumeMounts, v1.VolumeMount{Name: shmVolume, MountPath: shmPath})
	}
	if l.UseCraterStartScript {
		cm := &v1.ConfigMapVolumeSource{LocalObjectReference: v1.LocalObjectReference{Name: "custom-start-configmap"},
			DefaultMode: ptr.To(int32(scriptMode))}
		spec.Volumes = append(spec.Volumes, v1.Volume{Name: scriptVolume, VolumeSource: v1.VolumeSource{ConfigMap: cm}})
		c.VolumeMounts = append(c.VolumeMounts, v1.VolumeMount{Name: scriptVolume, ReadOnly: true, MountPath: startScript,
			SubPath: "start.sh"})
	}
	return nil
}
