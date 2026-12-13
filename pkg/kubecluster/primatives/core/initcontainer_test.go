package core

import (
	"errors"
	"testing"
	"time"

	"github.com/solidDoWant/backup-tool/pkg/kubecluster/helpers"
	th "github.com/solidDoWant/backup-tool/pkg/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestWaitForInitContainerCompletion(t *testing.T) {
	namespace := "test-ns"
	containerName := "bootstrap-instance"
	labelSelector := "cnpg.io/cluster=new-cluster"

	podWith := func(initContainer string, status *corev1.ContainerStatus) *corev1.Pod {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "new-cluster-1",
				Namespace: namespace,
				Labels:    map[string]string{"cnpg.io/cluster": "new-cluster"},
			},
			Spec: corev1.PodSpec{
				InitContainers: []corev1.Container{{Name: "bootstrap-controller"}, {Name: initContainer}},
			},
		}
		if status != nil {
			pod.Status.InitContainerStatuses = []corev1.ContainerStatus{*status}
		}
		return pod
	}

	terminated := func(exitCode int32, restarts int32) *corev1.ContainerStatus {
		return &corev1.ContainerStatus{
			Name:         containerName,
			RestartCount: restarts,
			State:        corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: exitCode}},
		}
	}

	backingOff := func(restarts int32) *corev1.ContainerStatus {
		return &corev1.ContainerStatus{
			Name:         containerName,
			RestartCount: restarts,
			State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
		}
	}

	tests := []struct {
		desc          string
		pod           *corev1.Pod
		wantErr       bool // expect any error (no successful completion)
		wantFailedErr bool // expect ErrInitContainerFailed specifically
	}{
		{desc: "succeeded first time returns the pod", pod: podWith(containerName, terminated(0, 0))},
		{desc: "succeeded after retries returns the pod", pod: podWith(containerName, terminated(0, 2))},
		{desc: "failed fewer times than allowed keeps waiting", pod: podWith(containerName, terminated(1, 1)), wantErr: true},
		{desc: "backing off below the limit keeps waiting", pod: podWith(containerName, backingOff(2)), wantErr: true},
		{desc: "failed run reaching the limit returns ErrInitContainerFailed", pod: podWith(containerName, terminated(1, 2)), wantErr: true, wantFailedErr: true},
		{desc: "backing off at the limit returns ErrInitContainerFailed", pod: podWith(containerName, backingOff(3)), wantErr: true, wantFailedErr: true},
		{desc: "still running keeps waiting", pod: podWith(containerName, &corev1.ContainerStatus{Name: containerName, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}), wantErr: true},
		{desc: "no status yet keeps waiting", pod: podWith(containerName, nil), wantErr: true},
		{desc: "pod without the init container errors", pod: podWith("something-else", nil), wantErr: true},
		{desc: "no pod times out", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			c, mockK8s := createTestClient()
			ctx := th.NewTestContext()

			if tt.pod != nil {
				_, err := mockK8s.CoreV1().Pods(namespace).Create(ctx, tt.pod, metav1.CreateOptions{})
				require.NoError(t, err)
			}

			pod, err := c.WaitForInitContainerCompletion(ctx, namespace, WaitForInitContainerCompletionOpts{
				MaxWaitTime:   helpers.MaxWaitTime(time.Second),
				LabelSelector: labelSelector,
				ContainerName: containerName,
				MaxFailures:   3,
			})
			if tt.wantErr {
				require.Error(t, err)
				assert.Nil(t, pod)
				assert.Equal(t, tt.wantFailedErr, errors.Is(err, ErrInitContainerFailed))
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, pod)
		})
	}
}
