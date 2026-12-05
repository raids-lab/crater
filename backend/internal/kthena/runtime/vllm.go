package runtime

import (
	"strconv"

	"github.com/raids-lab/crater/internal/serving"
)

const (
	servingProbePeriod     int64 = 10
	servingProbeTimeout    int64 = 5
	servingStartupFailures int64 = 180
)

func VLLMContainer(role *serving.RoleSpec, port int64, modelPath, modelName string, mount map[string]any) (map[string]any, error) {
	profile := &role.Entry
	resources := map[string]any{}
	requests, err := profile.Requests()
	if err != nil {
		return nil, err
	}
	for k, v := range requests {
		resources[string(k)] = v.String()
	}

	health := map[string]any{"path": "/health", "port": port}
	container := map[string]any{
		"name":  "engine",
		"image": profile.Image,
		"command": []any{
			"python3", "-m", "vllm.entrypoints.openai.api_server",
			"--model", modelPath, "--host", "0.0.0.0", "--port", strconv.FormatInt(port, 10),
			"--served-model-name", modelName, "--tensor-parallel-size", strconv.FormatInt(role.TensorParallel, 10),
		},
		"resources":      map[string]any{"requests": resources, "limits": resources},
		"volumeMounts":   []any{mount, map[string]any{"name": "dshm", "mountPath": "/dev/shm"}},
		"ports":          []any{map[string]any{"name": "http", "containerPort": port}},
		"readinessProbe": map[string]any{"httpGet": health, "periodSeconds": servingProbePeriod, "timeoutSeconds": servingProbeTimeout},
		"startupProbe": map[string]any{
			"httpGet": health, "periodSeconds": servingProbePeriod, "timeoutSeconds": servingProbeTimeout,
			"failureThreshold": servingStartupFailures,
		},
	}
	return container, nil
}
