package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"nightshift/internal/config"
	"nightshift/internal/store"
)

// K8sRuntime launches Nightshift agent runs as Kubernetes Jobs with Job-owned Secrets.
type K8sRuntime struct {
	client kubernetes.Interface
	cfg    *config.Config
}

// NewK8sRuntime creates a Kubernetes Runtime using in-cluster config (falling back to default kubeconfig).
func NewK8sRuntime(cfg *config.Config) (*K8sRuntime, error) {
	rc, err := rest.InClusterConfig()
	if err != nil {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		rc, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("kubernetes config: %w", err)
		}
	}
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, fmt.Errorf("kubernetes client: %w", err)
	}
	return &K8sRuntime{client: cs, cfg: cfg}, nil
}

func (k *K8sRuntime) secretRef(name, key string) *corev1.EnvVarSource {
	return &corev1.EnvVarSource{
		SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: name},
			Key:                  key,
		},
	}
}

func (k *K8sRuntime) imagePullSecrets() []corev1.LocalObjectReference {
	var out []corev1.LocalObjectReference
	for _, s := range k.cfg.K8sImagePullSecrets {
		out = append(out, corev1.LocalObjectReference{Name: s})
	}
	return out
}

func (k *K8sRuntime) resources() corev1.ResourceRequirements {
	req := corev1.ResourceList{}
	lim := corev1.ResourceList{}
	if q, err := resource.ParseQuantity(k.cfg.AgentCPURequest); err == nil {
		req[corev1.ResourceCPU] = q
	}
	if q, err := resource.ParseQuantity(k.cfg.AgentMemRequest); err == nil {
		req[corev1.ResourceMemory] = q
	}
	if q, err := resource.ParseQuantity(k.cfg.AgentCPULimit); err == nil {
		lim[corev1.ResourceCPU] = q
	}
	if q, err := resource.ParseQuantity(k.cfg.AgentMemLimit); err == nil {
		lim[corev1.ResourceMemory] = q
	}
	return corev1.ResourceRequirements{Requests: req, Limits: lim}
}

// StartAgent creates a suspended Job, attaches a Job-owned Secret containing user credentials,
// unsuspends the Job, waits for the Pod to start, and returns a live log stream.
func (k *K8sRuntime) StartAgent(ctx context.Context, spec StartAgentSpec) (string, io.ReadCloser, func() error, error) {
	ns := k.cfg.K8sNamespace
	shortID := spec.RunID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	jobName := "nightshift-" + strings.ToLower(shortID)
	secName := "nightshift-sec-" + strings.ToLower(shortID)

	suspend := true
	backoff := int32(0)
	ttl := k.cfg.K8sJobTTLSeconds
	if ttl <= 0 {
		ttl = 300
	}
	deadline := int64(spec.Timeout.Seconds())
	if deadline <= 0 {
		deadline = int64(k.cfg.TaskTimeoutMinutes * 60)
	}

	volumes := []corev1.Volume{
		{Name: "work", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	}
	mounts := []corev1.VolumeMount{
		{Name: "work", MountPath: "/work"},
	}
	if k.cfg.K8sClaudeHomePVC != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "claude-home",
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: k.cfg.K8sClaudeHomePVC},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{
			Name:      "claude-home",
			MountPath: "/home/agent/.claude",
			SubPath:   "claude-home/" + store.EncodeKey(spec.UserSub),
		})
	}

	env := []corev1.EnvVar{
		{Name: "CLAUDE_CODE_OAUTH_TOKEN", ValueFrom: k.secretRef(secName, "claude-token")},
		{Name: "GH_TOKEN", ValueFrom: k.secretRef(secName, "gh-token")},
		{Name: "COPILOT_GITHUB_TOKEN", ValueFrom: k.secretRef(secName, "copilot-token")},
		{Name: "GEMINI_API_KEY", ValueFrom: k.secretRef(secName, "antigravity-token")},
		{Name: "NIGHTSHIFT_AGENT", Value: spec.Agent},
		{Name: "NIGHTSHIFT_RUN_TOKEN", ValueFrom: k.secretRef(secName, "run-token")},
		{Name: "NIGHTSHIFT_RUN_ID", Value: spec.RunID},
		{Name: "NIGHTSHIFT_INTERNAL_URL", Value: spec.InternalURL},
	}
	if spec.GitName != "" {
		env = append(env, corev1.EnvVar{Name: "NIGHTSHIFT_GIT_NAME", Value: spec.GitName})
	}
	if spec.GitEmail != "" {
		env = append(env, corev1.EnvVar{Name: "NIGHTSHIFT_GIT_EMAIL", Value: spec.GitEmail})
	}

	labels := map[string]string{
		"app.kubernetes.io/name":       "nightshift-agent",
		"app.kubernetes.io/managed-by": "nightshift",
		"nightshift/run-id":            spec.RunID,
	}

	runAsNonRoot := true
	allowPrivEsc := false
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: ns,
			Labels:    labels,
		},
		Spec: batchv1.JobSpec{
			Suspend:                 &suspend,
			BackoffLimit:            &backoff,
			TTLSecondsAfterFinished: &ttl,
			ActiveDeadlineSeconds:   &deadline,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy:      corev1.RestartPolicyNever,
					ServiceAccountName: k.cfg.K8sAgentServiceAccount,
					ImagePullSecrets:   k.imagePullSecrets(),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: &runAsNonRoot,
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Volumes: volumes,
					Containers: []corev1.Container{{
						Name:            "agent",
						Image:           k.cfg.AgentImage,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Command:         []string{"nightshift", "agent-run"},
						Env:             env,
						VolumeMounts:    mounts,
						Resources:       k.resources(),
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: &allowPrivEsc,
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{"ALL"},
							},
						},
					}},
				},
			},
		},
	}

	createdJob, err := k.client.BatchV1().Jobs(ns).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return "", nil, nil, fmt.Errorf("create job %s: %w", jobName, err)
	}

	blockOwner := true
	controller := true
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secName,
			Namespace: ns,
			Labels:    labels,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion:         "batch/v1",
				Kind:               "Job",
				Name:               createdJob.Name,
				UID:                createdJob.UID,
				Controller:         &controller,
				BlockOwnerDeletion: &blockOwner,
			}},
		},
		Type: corev1.SecretTypeOpaque,
		StringData: map[string]string{
			"claude-token":      spec.ClaudeToken,
			"gh-token":          spec.GHToken,
			"copilot-token":     spec.CopilotToken,
			"antigravity-token": spec.AntigravityToken,
			"run-token":         spec.RunToken,
		},
	}
	if _, err := k.client.CoreV1().Secrets(ns).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		_ = k.StopAgent(context.Background(), jobName)
		return "", nil, nil, fmt.Errorf("create secret %s: %w", secName, err)
	}

	if _, err := k.client.BatchV1().Jobs(ns).Patch(
		ctx,
		createdJob.Name,
		types.MergePatchType,
		[]byte(`{"spec":{"suspend":false}}`),
		metav1.PatchOptions{},
	); err != nil {
		_ = k.StopAgent(context.Background(), jobName)
		return "", nil, nil, fmt.Errorf("unsuspend job %s: %w", jobName, err)
	}

	podName, err := k.waitForPodStarted(ctx, ns, "job-name="+jobName, 3*time.Minute)
	if err != nil {
		_ = k.StopAgent(context.Background(), jobName)
		return "", nil, nil, err
	}

	logs, err := k.client.CoreV1().Pods(ns).GetLogs(podName, &corev1.PodLogOptions{
		Container: "agent",
		Follow:    true,
	}).Stream(ctx)
	if err != nil {
		return jobName, nil, func() error { return k.waitForJob(context.Background(), ns, jobName) }, nil
	}

	waitFn := func() error {
		return k.waitForJob(context.Background(), ns, jobName)
	}
	return jobName, logs, waitFn, nil
}

func (k *K8sRuntime) waitForPodStarted(ctx context.Context, ns, selector string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		pods, err := k.client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err == nil && len(pods.Items) > 0 {
			pod := pods.Items[0]
			switch pod.Status.Phase {
			case corev1.PodRunning, corev1.PodSucceeded, corev1.PodFailed:
				return pod.Name, nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	return "", fmt.Errorf("timed out waiting for agent pod (%s)", selector)
}

func (k *K8sRuntime) waitForJob(ctx context.Context, ns, jobName string) error {
	for {
		job, err := k.client.BatchV1().Jobs(ns).Get(ctx, jobName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return fmt.Errorf("job deleted")
			}
			return err
		}
		if job.Status.Succeeded > 0 {
			return nil
		}
		if job.Status.Failed > 0 {
			return fmt.Errorf("job failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func (k *K8sRuntime) StopAgent(ctx context.Context, runtimeRef string) error {
	bg := metav1.DeletePropagationBackground
	err := k.client.BatchV1().Jobs(k.cfg.K8sNamespace).Delete(ctx, runtimeRef, metav1.DeleteOptions{
		PropagationPolicy: &bg,
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (k *K8sRuntime) RunUsageProbe(ctx context.Context, userSub, claudeToken string) (*store.UsageSnapshot, error) {
	ns := k.cfg.K8sNamespace
	probeID := store.NewID(6)
	jobName := "nightshift-usage-" + probeID
	secName := "nightshift-usage-sec-" + probeID
	defer func() {
		_ = k.StopAgent(context.Background(), jobName)
	}()

	suspend := true
	backoff := int32(0)
	ttl := int32(60)
	deadline := int64(180)
	labels := map[string]string{
		"app.kubernetes.io/name":       "nightshift-usage",
		"app.kubernetes.io/managed-by": "nightshift",
	}

	runAsNonRoot := true
	allowPrivEsc := false
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: jobName, Namespace: ns, Labels: labels},
		Spec: batchv1.JobSpec{
			Suspend:                 &suspend,
			BackoffLimit:            &backoff,
			TTLSecondsAfterFinished: &ttl,
			ActiveDeadlineSeconds:   &deadline,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy:      corev1.RestartPolicyNever,
					ServiceAccountName: k.cfg.K8sAgentServiceAccount,
					ImagePullSecrets:   k.imagePullSecrets(),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: &runAsNonRoot,
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Containers: []corev1.Container{{
						Name:            "usage",
						Image:           k.cfg.AgentImage,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Command:         []string{"nightshift", "agent-usage"},
						Env: []corev1.EnvVar{
							{Name: "CLAUDE_CODE_OAUTH_TOKEN", ValueFrom: k.secretRef(secName, "claude-token")},
						},
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: &allowPrivEsc,
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{"ALL"},
							},
						},
					}},
				},
			},
		},
	}

	createdJob, err := k.client.BatchV1().Jobs(ns).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return nil, err
	}
	blockOwner := true
	controller := true
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secName,
			Namespace: ns,
			Labels:    labels,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion:         "batch/v1",
				Kind:               "Job",
				Name:               createdJob.Name,
				UID:                createdJob.UID,
				Controller:         &controller,
				BlockOwnerDeletion: &blockOwner,
			}},
		},
		Type:       corev1.SecretTypeOpaque,
		StringData: map[string]string{"claude-token": claudeToken},
	}
	if _, err := k.client.CoreV1().Secrets(ns).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		return nil, err
	}
	if _, err := k.client.BatchV1().Jobs(ns).Patch(
		ctx,
		createdJob.Name,
		types.MergePatchType,
		[]byte(`{"spec":{"suspend":false}}`),
		metav1.PatchOptions{},
	); err != nil {
		return nil, err
	}

	podName, err := k.waitForPodStarted(ctx, ns, "job-name="+jobName, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	_ = k.waitForJob(ctx, ns, jobName)

	rc, err := k.client.CoreV1().Pods(ns).GetLogs(podName, &corev1.PodLogOptions{Container: "usage"}).Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, rc)

	var snap store.UsageSnapshot
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &snap); err != nil {
		return nil, fmt.Errorf("parse usage probe output: %w (%s)", err, clip(buf.String(), 300))
	}
	if snap.CheckedAt.IsZero() {
		snap.CheckedAt = time.Now().UTC()
	}
	return &snap, nil
}
