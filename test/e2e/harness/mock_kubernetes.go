package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	// PodsResource and ServicesResource are the resources the controller watches
	PodsResource     = "pods"
	ServicesResource = "services"

	// initialEventsEndAnnotation marks the bookmark that ends the initial
	// events of a watch list request
	initialEventsEndAnnotation = "k8s.io/initial-events-end"
)

// MockKubernetesAPI is a minimal Kubernetes API server for the controller.
// It serves list and watch requests for pods and services, including the
// streaming watch list that client-go uses by default, from objects that the
// test adds, updates and deletes. It is safe for concurrent use.
type MockKubernetesAPI struct {
	Server *httptest.Server

	mu              sync.Mutex
	resourceVersion int
	// objects holds the current objects by resource and namespace/name
	objects map[string]map[string]runtime.Object
	// events holds every change, in order, for watches to replay
	events   []watchEvent
	changed  chan struct{}
	requests []KubernetesRequest
	done     chan struct{}
}

// KubernetesRequest is a request received by the mock Kubernetes API
type KubernetesRequest struct {
	Resource  string
	Namespace string
	Watch     bool
}

type watchEvent struct {
	Type            string
	Resource        string
	Namespace       string
	ResourceVersion int
	Object          runtime.Object
}

// NewMockKubernetesAPI starts a mock Kubernetes API server. It is closed when
// the test ends.
func NewMockKubernetesAPI(t *testing.T) *MockKubernetesAPI {
	t.Helper()

	mock := &MockKubernetesAPI{
		objects: map[string]map[string]runtime.Object{
			PodsResource:     {},
			ServicesResource: {},
		},
		changed: make(chan struct{}),
		done:    make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/{resource}", mock.serveResource)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/{resource}", mock.serveResource)
	mock.Server = httptest.NewServer(mux)

	t.Cleanup(func() {
		// Open watches block until they are told to stop, and Close waits
		// for them
		close(mock.done)
		mock.Server.Close()
	})

	return mock
}

// KubeConfig writes a kubeconfig file for the mock API and returns its path
func (m *MockKubernetesAPI) KubeConfig(t *testing.T) string {
	t.Helper()

	kubeConfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: mock
  cluster:
    server: %s
contexts:
- name: mock
  context:
    cluster: mock
    user: mock
current-context: mock
users:
- name: mock
  user: {}
`, m.Server.URL)

	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte(kubeConfig), 0600); err != nil {
		t.Fatalf("failed to write kubeconfig: %v", err)
	}
	return path
}

// ApplyPod creates the pod, or replaces it if it exists
func (m *MockKubernetesAPI) ApplyPod(pod *corev1.Pod) {
	pod = pod.DeepCopy()
	pod.TypeMeta = metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"}
	m.apply(PodsResource, pod)
}

// DeletePod deletes the pod
func (m *MockKubernetesAPI) DeletePod(namespace, name string) {
	m.delete(PodsResource, namespace, name)
}

// ApplyService creates the service, or replaces it if it exists
func (m *MockKubernetesAPI) ApplyService(service *corev1.Service) {
	service = service.DeepCopy()
	service.TypeMeta = metav1.TypeMeta{Kind: "Service", APIVersion: "v1"}
	m.apply(ServicesResource, service)
}

// DeleteService deletes the service
func (m *MockKubernetesAPI) DeleteService(namespace, name string) {
	m.delete(ServicesResource, namespace, name)
}

// Requests returns the requests received so far
func (m *MockKubernetesAPI) Requests() []KubernetesRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]KubernetesRequest(nil), m.requests...)
}

// WaitForWatch waits until the controller watches the resource in the
// namespace, or in all namespaces if namespace is empty. Changes made after
// that are delivered as watch events instead of being part of the initial list.
func (m *MockKubernetesAPI) WaitForWatch(t *testing.T, resource, namespace string) {
	t.Helper()

	Eventually(t, DefaultWaitTimeout, func() error {
		for _, request := range m.Requests() {
			if request.Watch && request.Resource == resource && request.Namespace == namespace {
				return nil
			}
		}
		return fmt.Errorf("no watch for %s in namespace %q yet", resource, namespace)
	})
}

func (m *MockKubernetesAPI) apply(resource string, object runtime.Object) {
	accessor, err := metaAccessor(object)
	if err != nil {
		panic(err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	key := accessor.GetNamespace() + "/" + accessor.GetName()
	eventType := "ADDED"
	if _, exists := m.objects[resource][key]; exists {
		eventType = "MODIFIED"
	}

	m.resourceVersion++
	accessor.SetResourceVersion(strconv.Itoa(m.resourceVersion))
	m.objects[resource][key] = object
	m.recordEvent(eventType, resource, accessor.GetNamespace(), object)
}

func (m *MockKubernetesAPI) delete(resource, namespace, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := namespace + "/" + name
	object, exists := m.objects[resource][key]
	if !exists {
		return
	}
	delete(m.objects[resource], key)

	m.resourceVersion++
	object = object.DeepCopyObject()
	accessor, _ := metaAccessor(object)
	accessor.SetResourceVersion(strconv.Itoa(m.resourceVersion))
	m.recordEvent("DELETED", resource, namespace, object)
}

// recordEvent stores the event and wakes up the watches. The caller must hold m.mu.
func (m *MockKubernetesAPI) recordEvent(eventType, resource, namespace string, object runtime.Object) {
	m.events = append(m.events, watchEvent{
		Type:            eventType,
		Resource:        resource,
		Namespace:       namespace,
		ResourceVersion: m.resourceVersion,
		Object:          object,
	})
	close(m.changed)
	m.changed = make(chan struct{})
}

func (m *MockKubernetesAPI) serveResource(w http.ResponseWriter, r *http.Request) {
	resource := r.PathValue("resource")
	namespace := r.PathValue("namespace")
	if resource != PodsResource && resource != ServicesResource {
		http.NotFound(w, r)
		return
	}

	query := r.URL.Query()
	isWatch := query.Get("watch") == "true" || query.Get("watch") == "1"

	m.mu.Lock()
	m.requests = append(m.requests, KubernetesRequest{Resource: resource, Namespace: namespace, Watch: isWatch})
	m.mu.Unlock()

	if isWatch {
		m.serveWatch(w, r, resource, namespace)
		return
	}
	m.serveList(w, resource, namespace)
}

func (m *MockKubernetesAPI) serveList(w http.ResponseWriter, resource, namespace string) {
	m.mu.Lock()
	objects := m.currentObjects(resource, namespace)
	listMeta := metav1.ListMeta{ResourceVersion: strconv.Itoa(m.resourceVersion)}
	m.mu.Unlock()

	var list runtime.Object
	switch resource {
	case PodsResource:
		podList := &corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}, ListMeta: listMeta}
		for _, object := range objects {
			podList.Items = append(podList.Items, *object.(*corev1.Pod))
		}
		list = podList
	case ServicesResource:
		serviceList := &corev1.ServiceList{TypeMeta: metav1.TypeMeta{Kind: "ServiceList", APIVersion: "v1"}, ListMeta: listMeta}
		for _, object := range objects {
			serviceList.Items = append(serviceList.Items, *object.(*corev1.Service))
		}
		list = serviceList
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
}

// serveWatch streams watch events. With sendInitialEvents=true it starts with
// the current objects and a bookmark, like a watch list request to a real API
// server. Otherwise it starts after the requested resource version.
func (m *MockKubernetesAPI) serveWatch(w http.ResponseWriter, r *http.Request, resource, namespace string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	query := r.URL.Query()
	timeout := 5 * time.Minute
	if seconds, err := strconv.Atoi(query.Get("timeoutSeconds")); err == nil && seconds > 0 {
		timeout = time.Duration(seconds) * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	encoder := json.NewEncoder(w)
	send := func(eventType string, object runtime.Object) bool {
		event := struct {
			Type   string         `json:"type"`
			Object runtime.Object `json:"object"`
		}{eventType, object}
		if err := encoder.Encode(&event); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	m.mu.Lock()
	var initialObjects []runtime.Object
	var bookmarkVersion int
	sendInitialEvents := query.Get("sendInitialEvents") == "true"
	if sendInitialEvents {
		initialObjects = m.currentObjects(resource, namespace)
		bookmarkVersion = m.resourceVersion
	}
	sinceVersion, _ := strconv.Atoi(query.Get("resourceVersion"))
	if sendInitialEvents || sinceVersion == 0 {
		sinceVersion = m.resourceVersion
	}
	m.mu.Unlock()

	if sendInitialEvents {
		for _, object := range initialObjects {
			if !send("ADDED", object) {
				return
			}
		}
		if !send("BOOKMARK", bookmark(resource, bookmarkVersion)) {
			return
		}
	}

	for {
		m.mu.Lock()
		var pending []watchEvent
		for _, event := range m.events {
			if event.ResourceVersion > sinceVersion && event.Resource == resource &&
				(namespace == "" || event.Namespace == namespace) {
				pending = append(pending, event)
			}
		}
		if len(m.events) > 0 {
			sinceVersion = max(sinceVersion, m.events[len(m.events)-1].ResourceVersion)
		}
		changed := m.changed
		m.mu.Unlock()

		for _, event := range pending {
			if !send(event.Type, event.Object) {
				return
			}
		}

		select {
		case <-changed:
		case <-timer.C:
			return
		case <-r.Context().Done():
			return
		case <-m.done:
			return
		}
	}
}

// currentObjects returns the objects of a resource in the namespace, or in
// all namespaces if namespace is empty. The caller must hold m.mu.
func (m *MockKubernetesAPI) currentObjects(resource, namespace string) []runtime.Object {
	var objects []runtime.Object
	for _, object := range m.objects[resource] {
		accessor, _ := metaAccessor(object)
		if namespace == "" || accessor.GetNamespace() == namespace {
			objects = append(objects, object.DeepCopyObject())
		}
	}
	return objects
}

// bookmark returns the bookmark that ends the initial events of a watch list
func bookmark(resource string, resourceVersion int) runtime.Object {
	meta := metav1.ObjectMeta{
		ResourceVersion: strconv.Itoa(resourceVersion),
		Annotations:     map[string]string{initialEventsEndAnnotation: "true"},
	}
	if resource == ServicesResource {
		return &corev1.Service{TypeMeta: metav1.TypeMeta{Kind: "Service", APIVersion: "v1"}, ObjectMeta: meta}
	}
	return &corev1.Pod{TypeMeta: metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"}, ObjectMeta: meta}
}

func metaAccessor(object runtime.Object) (metav1.Object, error) {
	accessor, ok := object.(metav1.Object)
	if !ok {
		return nil, fmt.Errorf("%T has no object metadata", object)
	}
	return accessor, nil
}

// LogstashPod returns a running pod with the given IP and annotations
func LogstashPod(namespace, name, podIP string, annotations map[string]string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   namespace,
			Name:        name,
			Annotations: annotations,
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: podIP,
		},
	}
}

// LogstashService returns a service with the given annotations
func LogstashService(namespace, name string, annotations map[string]string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   namespace,
			Name:        name,
			Annotations: annotations,
		},
	}
}
