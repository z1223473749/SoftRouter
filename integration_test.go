package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lightsail"
	"github.com/aws/aws-sdk-go-v2/service/lightsail/types"
)

type fakeLightsail struct {
	start time.Time
	calls []string
}

func (f *fakeLightsail) GetInstances(_ context.Context, input *lightsail.GetInstancesInput, _ ...func(*lightsail.Options)) (*lightsail.GetInstancesOutput, error) {
	instance := func(name, bundle string) types.Instance {
		return types.Instance{Name: aws.String(name), BundleId: aws.String(bundle),
			Networking: &types.InstanceNetworking{MonthlyTransfer: &types.MonthlyTransfer{GbPerMonthAllocated: aws.Int32(1000)}}}
	}
	if input.PageToken == nil {
		return &lightsail.GetInstancesOutput{Instances: []types.Instance{instance("primary", "medium_3_0")}, NextPageToken: aws.String("second")}, nil
	}
	return &lightsail.GetInstancesOutput{Instances: []types.Instance{instance("member", "medium_ipv6_3_0"), instance("other", "nano_3_0")}}, nil
}

func (f *fakeLightsail) GetInstanceMetricData(_ context.Context, input *lightsail.GetInstanceMetricDataInput, _ ...func(*lightsail.Options)) (*lightsail.GetInstanceMetricDataOutput, error) {
	f.calls = append(f.calls, *input.InstanceName+"/"+string(input.MetricName))
	value := 75e9
	if input.MetricName == types.InstanceMetricNameNetworkOut {
		value = 125e9
	}
	point := types.MetricDatapoint{Timestamp: &f.start, Sum: aws.Float64(value)}
	previous := f.start.Add(-time.Hour)
	return &lightsail.GetInstanceMetricDataOutput{MetricData: []types.MetricDatapoint{
		point, point, {Timestamp: &previous, Sum: aws.Float64(900e9)},
	}}, nil
}

func TestLightsailAccountsForPoolMembersAcrossPages(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	api := &fakeLightsail{start: start}
	nodes, err := readRegion(context.Background(), api, "us-east-1", []nodeSpec{
		{ID: "a", Instance: "primary"}, {ID: "b", Instance: "member"},
	}, start.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	q := nodes["a"].quota
	if q == nil || !q.Shared || q.Allocated != 2e12 || q.Inbound != 150e9 || q.Outbound != 250e9 || q.Used != 400e9 || nodes["b"].quota != q || len(api.calls) != 4 {
		t.Fatalf("bad quota: %+v; calls: %v", q, api.calls)
	}
}

func TestQuotaSwitchRequiresUsableIndependentPool(t *testing.T) {
	now := time.Now()
	quota := func(pool string, used int64) *quotaInfo {
		return &quotaInfo{Pool: pool, Used: used, Allocated: 100, End: now.Add(time.Hour), UpdatedAt: now}
	}
	a := &app{
		cfg: config{QuotaPercent: 95, Groups: []groupSpec{{Tag: "one", Primary: "a"}},
			Nodes: []nodeSpec{{ID: "a"}, {ID: "b"}}},
		probes: map[string]probeState{"a": {status: "healthy", good: 10}, "b": {status: "healthy", good: 10}},
		cloud:  map[string]cloudNode{"a": {quota: quota("same", 96)}, "b": {quota: quota("same", 96)}},
	}
	actual := map[string]selectorStatus{"one": {Now: "a", All: []string{"a", "b"}}}
	if got := a.desiredGroups(actual, now); len(got) != 0 {
		t.Fatalf("should keep same pool: %v", got)
	}
	a.cloud["b"] = cloudNode{quota: quota("independent", 10)}
	if got := a.desiredGroups(actual, now); !reflect.DeepEqual(got, map[string]string{"one": "b"}) {
		t.Fatalf("should use independent pool: %v", got)
	}
	if got := a.desiredGroups(actual, now.Add(25*time.Minute)); len(got) != 0 {
		t.Fatalf("should ignore stale quota: %v", got)
	}
}

func TestAutomaticFailoverAndRecovery(t *testing.T) {
	a := &app{
		cfg: config{
			Groups: []groupSpec{{Tag: "east", Primary: "a"}, {Tag: "west", Primary: "b"}},
			Nodes:  []nodeSpec{{ID: "a"}, {ID: "b"}},
		},
		probes: map[string]probeState{
			"a": {status: "healthy", good: 10},
			"b": {status: "healthy", good: 10},
		},
	}
	actual := map[string]selectorStatus{
		"east": {Now: "a", All: []string{"a", "b"}},
		"west": {Now: "b", All: []string{"a", "b"}},
	}
	assertDesired := func(want map[string]string) {
		t.Helper()
		if got := a.desiredGroups(actual, time.Now()); !reflect.DeepEqual(got, want) {
			t.Fatalf("desired %v, want %v", got, want)
		}
	}
	assertDesired(map[string]string{})
	a.probes["a"] = probeState{status: "down", bad: failoverChecks - 1}
	assertDesired(map[string]string{})
	a.probes["a"] = probeState{status: "down", bad: failoverChecks}
	assertDesired(map[string]string{"east": "b"})

	// The same selector layout may come from an outage or a legacy manual pin.
	actual["east"] = actual["west"]
	a.probes["a"] = probeState{status: "healthy", good: recoveryChecks - 1}
	assertDesired(map[string]string{})
	a.probes["a"] = probeState{status: "healthy", good: recoveryChecks}
	assertDesired(map[string]string{"east": "a"})

	a.probes["b"] = probeState{status: "down", bad: failoverChecks}
	a.probes["a"] = probeState{status: "healthy", good: standbyChecks - 1}
	assertDesired(map[string]string{})
	a.probes["a"] = probeState{status: "healthy", good: standbyChecks}
	assertDesired(map[string]string{"east": "a", "west": "a"})
	a.probes["a"] = probeState{status: "down", bad: failoverChecks}
	assertDesired(map[string]string{})
}

func TestSecondSelectorFailureRollsBackFirst(t *testing.T) {
	groups := map[string]string{"route-a": "a", "route-b": "b"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := r.URL.Path[len("/proxies/"):]
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(selectorStatus{Now: groups[tag], All: []string{"a", "b"}})
			return
		}
		var update map[string]string
		json.NewDecoder(r.Body).Decode(&update)
		if tag == "route-b" && update["name"] == "a" {
			http.Error(w, "failure", http.StatusBadGateway)
			return
		}
		groups[tag] = update["name"]
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	a := &app{cfg: config{ClashURL: server.URL, Groups: []groupSpec{{Tag: "route-a"}, {Tag: "route-b"}}}, client: server.Client()}
	actual, err := a.readGroups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	err = a.applyGroups(context.Background(), actual, map[string]string{"route-a": "b", "route-b": "a"})
	if err == nil {
		t.Fatal("expected a failed second switch")
	}
	if got := a.active; !reflect.DeepEqual(got, map[string]string{"route-a": "a", "route-b": "b"}) {
		t.Fatalf("failed to restore previous selectors: %v", got)
	}
}

func TestConnectionLogKeepsLatestThousand(t *testing.T) {
	a := &app{connections: map[string]connectionRow{}}
	sample := clashConnections{Connections: make([]clashConnection, connectionLimit+1)}
	for i := range sample.Connections {
		sample.Connections[i] = clashConnection{ID: fmt.Sprintf("id-%04d", i), Up: 1}
	}
	now := time.Now()
	a.updateRouter(sample, now, nil, nil, nil)
	if len(a.router.Connections) != connectionLimit || len(a.connections) != connectionLimit {
		t.Fatal("log and backing store must both enforce the retention limit")
	}
	evicted := sample.Connections[connectionLimit].ID
	a.updateRouter(sample, now.Add(time.Hour), nil, nil, nil)
	if _, exists := a.connections[evicted]; exists || !a.router.Connections[0].Seen.Equal(now) {
		t.Fatal("idle connections should neither reappear nor expire based on time")
	}
	sample.Connections[connectionLimit].Up++
	a.updateRouter(sample, now.Add(2*time.Hour), nil, nil, nil)
	if a.router.Connections[0].ID != evicted || len(a.connections) != connectionLimit {
		t.Fatal("new traffic should return the connection to the front and evict an older entry")
	}
}
