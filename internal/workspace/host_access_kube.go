package workspace

import (
	"fmt"
	"strings"
)

// podHarmless are the fields of a pod's spec that ask for nothing of its node or
// of the installation's namespace, or that cxz refuses to have changed.
var podHarmless = keySet("activeDeadlineSeconds affinity dnsConfig dnsPolicy enableServiceLinks hostAliases hostname hostUsers imagePullSecrets nodeName nodeSelector os overhead " +
	"preemptionPolicy priority priorityClassName readinessGates resourceClaims resources restartPolicy runtimeClassName schedulerName schedulingGates setHostnameAsFQDN shareProcessNamespace " +
	"subdomain terminationGracePeriodSeconds tolerations topologySpreadConstraints")

// podTemplate judges a project's inline pod template. It comes with the project
// and whoever may add one writes it, unlike a PodTemplate in the namespace,
// which the cluster decides who may write.
func (r *reach) podTemplate(t map[string]any) {
	v, err := normalized(t)
	if err != nil {
		r.unclear("", "a pod template that is not JSON", nil)
		return
	}
	t, _ = v.(map[string]any)
	if annotations := obj(obj(t, "metadata"), "annotations"); annotations != nil {
		for _, name := range sorted(annotations) {
			if strings.HasPrefix(name, "container.apparmor.security.beta.kubernetes.io/") && text(annotations[name]) != "runtime/default" {
				r.add(pointer("/metadata/annotations", name), "changes the confinement of the container: "+quote(text(annotations[name])), annotations[name])
			}
		}
	}
	spec := obj(t, "spec")
	for _, key := range sorted(spec) {
		v, here := spec[key], pointer("/spec", key)
		switch key {
		case "hostNetwork", "hostPID", "hostIPC":
			if v != nil && v != false {
				r.add(here, "shares a namespace with the node: "+strings.TrimPrefix(key, "host"), v)
			}
		case "serviceAccountName", "serviceAccount":
			r.add(here, "acts in the cluster as a service account: "+quote(fmt.Sprint(v)), v)
		case "automountServiceAccountToken":
			if v != nil && v != false {
				r.add(here, "acts in the cluster as a service account", v)
			}
		case "securityContext":
			r.podSecurity(here, v)
		case "volumes":
			each(here, v, r.podVolume)
		case "containers", "initContainers", "ephemeralContainers":
			each(here, v, r.podContainer)
		default:
			if !podHarmless[key] {
				r.unclear(here, key, v)
			}
		}
	}
}

func (r *reach) podVolume(at string, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		r.unclear(at, "volume", v)
		return
	}
	for _, key := range sorted(m) {
		here := pointer(at, key)
		switch key {
		case "name", "emptyDir", "configMap", "downwardAPI", "image", "ephemeral":
		case "hostPath":
			r.add(here, "mounts a path of the node: "+quote(text(obj(m, key)["path"])), m[key])
		case "secret":
			r.add(here, "reads a Secret of the namespace: "+quote(text(obj(m, key)["secretName"])), m[key])
		case "persistentVolumeClaim":
			r.add(here, "mounts a volume of the namespace: "+quote(text(obj(m, key)["claimName"])), m[key])
		case "projected":
			each(pointer(here, "sources"), obj(m, key)["sources"], func(at string, v any) {
				source, _ := v.(map[string]any)
				for _, kind := range sorted(source) {
					if kind != "configMap" && kind != "downwardAPI" {
						r.add(pointer(at, kind), "reads a credential of the namespace: "+quote(kind), v)
					}
				}
			})
		default:
			r.unclear(here, key, m[key])
		}
	}
}

func (r *reach) podContainer(at string, v any) {
	c, ok := v.(map[string]any)
	if !ok {
		r.unclear(at, "container", v)
		return
	}
	if v, ok := c["securityContext"]; ok {
		r.podSecurity(pointer(at, "securityContext"), v)
	}
	each(pointer(at, "ports"), c["ports"], func(at string, v any) {
		if m, ok := v.(map[string]any); ok && m["hostPort"] != nil {
			r.add(pointer(at, "hostPort"), "listens on a port of the node: "+quote(fmt.Sprint(m["hostPort"])), v)
		}
	})
	secret := func(at string, v any) {
		name := ""
		if m, ok := v.(map[string]any); ok {
			name = text(m["name"])
		}
		r.add(at, "reads a Secret of the namespace: "+quote(name), v)
	}
	each(pointer(at, "env"), c["env"], func(at string, v any) {
		if ref, ok := dig(v, "valueFrom", "secretKeyRef"); ok {
			secret(pointer(at, "valueFrom", "secretKeyRef"), ref)
		}
	})
	each(pointer(at, "envFrom"), c["envFrom"], func(at string, v any) {
		if ref, ok := dig(v, "secretRef"); ok {
			secret(pointer(at, "secretRef"), ref)
		}
	})
}

// podSecurity judges a security context, of a pod or of a container.
func (r *reach) podSecurity(at string, v any) {
	if v == nil {
		return
	}
	c, ok := v.(map[string]any)
	if !ok {
		r.unclear(at, "securityContext", v)
		return
	}
	for _, key := range sorted(c) {
		v, here := c[key], pointer(at, key)
		switch key {
		case "privileged":
			if v != nil && v != false {
				r.add(here, "asks for a privileged container", v)
			}
		case "capabilities":
			each(pointer(here, "add"), obj(c, key)["add"], r.capability)
		case "seccompProfile", "appArmorProfile":
			if kind := text(obj(c, key)["type"]); kind != "RuntimeDefault" {
				r.add(here, "changes the confinement of the container: "+quote(kind), v)
			}
		case "procMount":
			if v != "Default" {
				r.add(here, "changes the confinement of the container: "+quote("procMount"), v)
			}
		case "seLinuxOptions", "windowsOptions":
			r.add(here, "changes the confinement of the container: "+quote(key), v)
		case "allowPrivilegeEscalation", "readOnlyRootFilesystem", "runAsUser", "runAsGroup", "runAsNonRoot", "fsGroup", "fsGroupChangePolicy",
			"supplementalGroups", "supplementalGroupsPolicy", "sysctls", "seLinuxChangePolicy":
		default:
			r.unclear(here, key, v)
		}
	}
}

// kubeTrust is the question a project's own settings raise before its pod is
// made.
func kubeTrust(p *Project) (*trust, error) {
	t := &trust{}
	if p.Kube == nil || len(p.Kube.PodTemplate) == 0 {
		return t, nil
	}
	label := "the project's pod_template:"
	r := &reach{}
	r.podTemplate(p.Kube.PodTemplate)
	b, err := normalized(p.Kube.PodTemplate)
	if err != nil {
		return nil, err
	}
	if t.rendered, err = trustDocument(label, b); err != nil {
		return nil, err
	}
	t.reaches(label, r.found)
	return t, nil
}
