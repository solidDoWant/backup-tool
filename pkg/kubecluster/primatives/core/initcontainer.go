package core

import (
	"errors"
	"time"

	"github.com/gravitational/trace"
	"github.com/solidDoWant/backup-tool/pkg/contexts"
	"github.com/solidDoWant/backup-tool/pkg/kubecluster/helpers"
	corev1 "k8s.io/api/core/v1"
)

// ErrInitContainerFailed is returned by WaitForInitContainerCompletion when the init container has
// failed opts.MaxFailures times. It is distinct from a timeout (the container is still running or
// retrying) so callers can tell the two apart. It is a plain sentinel (not trace.Errorf) so that
// errors.Is still matches it through a trace.Wrap.
var ErrInitContainerFailed = errors.New("init container failed")

type WaitForInitContainerCompletionOpts struct {
	helpers.MaxWaitTime
	// LabelSelector selects the pod, for when its name isn't known ahead of time.
	LabelSelector string
	// ContainerName is the init container to watch.
	ContainerName string
	// MaxFailures is how many failed runs of the init container are tolerated before giving up. The
	// kubelet retries a failed init container forever (with an exponential backoff capped at five
	// minutes), so this stands in for a Job's backoffLimit. Values below 1 are treated as 1.
	MaxFailures int
}

// WaitForInitContainerCompletion watches (rather than polls) the label-selected pod until its named
// init container exits successfully, and returns the pod. If the container has failed
// opts.MaxFailures times it returns ErrInitContainerFailed; if it does neither in time, a timeout
// error. A matched pod that doesn't have the init container at all is an error, since it will never
// complete.
func (c *Client) WaitForInitContainerCompletion(ctx *contexts.Context, namespace string, opts WaitForInitContainerCompletionOpts) (pod *corev1.Pod, err error) {
	ctx.Log.With("labelSelector", opts.LabelSelector, "container", opts.ContainerName, "maxFailures", opts.MaxFailures).Info("Waiting for init container to complete")
	defer ctx.Log.Info("Finished waiting for init container", ctx.Stopwatch.Keyval(), contexts.ErrorKeyvals(&err))

	maxFailures := max(opts.MaxFailures, 1)

	processEvent := func(_ *contexts.Context, pod *corev1.Pod) (*corev1.Pod, bool, error) {
		if !podHasInitContainer(pod, opts.ContainerName) {
			return nil, true, trace.Errorf("pod %q has no init container %q", helpers.FullName(pod), opts.ContainerName)
		}

		for _, status := range pod.Status.InitContainerStatuses {
			if status.Name != opts.ContainerName {
				continue
			}

			if terminated := status.State.Terminated; terminated != nil && terminated.ExitCode == 0 {
				return pod, true, nil
			}

			if failures := initContainerFailures(status); failures >= maxFailures {
				return nil, true, trace.Wrap(ErrInitContainerFailed, "init container %q of pod %q failed %d times", opts.ContainerName, helpers.FullName(pod), failures)
			}
		}

		return nil, false, nil
	}

	pod, err = helpers.WaitForResourceConditionByLabel(ctx.Child(), opts.MaxWait(15*time.Minute), c.client.CoreV1().Pods(namespace), opts.LabelSelector, processEvent)
	return pod, trace.Wrap(err, "failed waiting for init container %q of pod %q to complete", opts.ContainerName, opts.LabelSelector)
}

func podHasInitContainer(pod *corev1.Pod, name string) bool {
	for _, container := range pod.Spec.InitContainers {
		if container.Name == name {
			return true
		}
	}
	return false
}

// initContainerFailures counts the failed runs of an init container. Each restart follows a failed
// run (a successful init container isn't restarted); a run that has just failed and not yet been
// restarted adds one more.
func initContainerFailures(status corev1.ContainerStatus) int {
	failures := int(status.RestartCount)
	if terminated := status.State.Terminated; terminated != nil && terminated.ExitCode != 0 {
		failures++
	}
	return failures
}
