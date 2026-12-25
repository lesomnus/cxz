package workspace

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
)

func TestPodTemplateHostAccess(t *testing.T) {
	runtime := func(s string) string { return `{"spec":{"containers":[{"name":"runtime",` + s + `}]}}` }
	for _, tc := range []accessCase{
		{"hostPath", `{"spec":{"volumes":[{"name":"x","hostPath":{"path":"/"}}]}}`, `"/spec/volumes/0/hostPath": mounts a path of the node: "/"`},
		{"hostNetwork", `{"spec":{"hostNetwork":true}}`, "shares a namespace with the node: Network"},
		{"hostPID", `{"spec":{"hostPID":true}}`, "shares a namespace with the node: PID"},
		{"hostIPC", `{"spec":{"hostIPC":true}}`, "shares a namespace with the node: IPC"},
		{"privileged", runtime(`"securityContext":{"privileged":true}`), "asks for a privileged container"},
		{"a privileged sidecar", `{"spec":{"initContainers":[{"name":"x","image":"y","securityContext":{"privileged":true}}]}}`, "asks for a privileged container"},
		{"capabilities", runtime(`"securityContext":{"capabilities":{"add":["SYS_ADMIN"]}}`), `adds capabilities: "SYS_ADMIN"`},
		{"seccomp", `{"spec":{"securityContext":{"seccompProfile":{"type":"Unconfined"}}}}`, "changes the confinement"},
		{"hostPort", runtime(`"ports":[{"containerPort":80,"hostPort":80}]`), "listens on a port of the node"},
		{"a service account", `{"spec":{"serviceAccountName":"cxz-manager"}}`, `acts in the cluster as a service account: "cxz-manager"`},
		{"a token", `{"spec":{"volumes":[{"name":"x","projected":{"sources":[{"serviceAccountToken":{"path":"t"}}]}}]}}`, "reads a credential of the namespace"},
		{"another claim", `{"spec":{"volumes":[{"name":"x","persistentVolumeClaim":{"claimName":"cxz-manager"}}]}}`, "mounts a volume of the namespace"},
		{"a Secret", runtime(`"envFrom":[{"secretRef":{"name":"x"}}]`), `reads a Secret of the namespace: "x"`},
		{"a key of a Secret", runtime(`"env":[{"name":"A","valueFrom":{"secretKeyRef":{"name":"x","key":"y"}}}]`), `reads a Secret of the namespace: "x"`},
		{"an unknown field", `{"spec":{"nextThing":1}}`, "cannot tell"},
		{"an unknown volume", `{"spec":{"volumes":[{"name":"x","csi":{"driver":"y"}}]}}`, "cannot tell"},
		{"what the documentation shows", runtime(`"env":[{"name":"NODE_ENV","value":"test"}]`), ""},
		{"harmless", `{"metadata":{"annotations":{"a":"b"}},"spec":{"nodeSelector":{"gpu":"true"},"tolerations":[{"operator":"Exists"}],"hostNetwork":false,"securityContext":{"fsGroup":1000},"volumes":[{"name":"x","emptyDir":{}}],"containers":[{"name":"runtime","resources":{"limits":{"nvidia.com/gpu":"1"}}}]}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Project{Kube: &KubeProject{PodTemplate: template(t, tc.config)}}
			asked, err := kubeTrust(p)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if err = asked.decide(p, false); err != nil {
				got = err.Error()
			}
			expectAsked(t, got, tc.want)
			if err = asked.decide(p, true); err != nil {
				t.Fatal(err)
			}
			if err = asked.decide(p, false); err != nil {
				t.Fatal("asked again", err)
			}
		})
	}
}

// Nothing is asked of the cluster before a person has answered.
func TestAPodIsNotStartedBeforeItsTemplateIsTrusted(t *testing.T) {
	var asked []string
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	p, err := m.Register(t.Context(), "demo", `{"pod_template":{"spec":{"volumes":[{"name":"x","hostPath":{"path":"/"}}]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	asked = nil
	if _, err = m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: p.Id}); !configtrust.IsRequired(err) || len(asked) != 0 {
		t.Fatal(err, asked)
	}
	if _, err = m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: p.Id, TrustConfig: true}); configtrust.IsRequired(err) || !slices.ContainsFunc(asked, func(s string) bool { return strings.Contains(s, "persistentvolumeclaims") }) {
		t.Fatal(err, asked)
	}
}
