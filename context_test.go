package bugsnag

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kinbiko/jsonassert"
)

func TestContextWithMethods(t *testing.T) {
	t.Parallel()
	n, err := New(Configuration{APIKey: "1234abcd1234abcd1234abcd1234abcd", AppVersion: "1.2.3", ReleaseStage: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("WithBreadcrumb", func(t *testing.T) {
		t.Parallel()
		asJSON := func(s interface{}) string {
			b, err := json.Marshal(s)
			if err != nil {
				return "<<ERROR>>"
			}
			return string(b)
		}

		expLatest := Breadcrumb{Name: "latest"}
		expNewest := Breadcrumb{Name: "newest", Type: BCTypeLog, Metadata: map[string]interface{}{"md": 1}}

		ctx := n.WithBreadcrumb(context.Background(), expLatest)
		ctx = n.WithBreadcrumb(ctx, expNewest)

		bcs := makeBreadcrumbs(ctx)

		if len(bcs) != 2 {
			t.Fatalf("expected 2 breadcrumbs but got %d", len(bcs))
		}

		ja := jsonassert.New(t)
		ja.Assertf(asJSON(bcs[0]), `{ "timestamp": "<<PRESENCE>>", "name": "newest", "type": "log", "metaData": { "md": 1 } }`)
		ja.Assertf(asJSON(bcs[1]), `{ "timestamp": "<<PRESENCE>>", "name": "latest", "type": "manual" }`)
	})

	t.Run("WithUser", func(t *testing.T) {
		t.Parallel()
		exp := User{ID: "id", Name: "name", Email: "email"}
		if got := getAttachedContextData(n.WithUser(context.Background(), exp)).User; *got != exp {
			t.Errorf("expected that when I add '%+v' to the context what I get back ('%+v') should be equal", exp, got)
		}
	})

	t.Run("WithMetadata and WithMetadatum", func(t *testing.T) {
		t.Parallel()
		ctx := n.WithMetadatum(context.Background(), "app", "id", "15011-2")
		ctx = n.WithMetadata(ctx, "device", map[string]interface{}{"model": "15023-2"})
		md := n.Metadata(ctx)
		if appID, exp := md["app"]["id"], "15011-2"; appID != exp {
			t.Errorf("expected app.id to be '%s' but was '%s'", exp, appID)
		}
		if deviceModel, exp := md["device"]["model"], "15023-2"; deviceModel != exp {
			t.Errorf("expected device.model to be '%s' but was '%s'", exp, deviceModel)
		}
	})

	t.Run("nulls don't panic", func(t *testing.T) {
		t.Parallel()
		var ctx context.Context
		for _, tc := range []struct {
			name        string
			panickyFunc func()
		}{
			{"WithBreadcrumb", func() { n.WithBreadcrumb(ctx, Breadcrumb{}) }},
			{"WithFeatureFlag", func() { n.WithFeatureFlag(ctx, "search", "beta") }},
			{"WithBugsnagContext", func() { n.WithBugsnagContext(ctx, "whatever") }},
			{"WithMetadata", func() { n.WithMetadata(ctx, "whatever", map[string]interface{}{}) }},
			{"WithMetadatum", func() { n.WithMetadatum(ctx, "whatever", "foo", "bar") }},
			{"WithUser", func() { n.WithUser(ctx, User{}) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("got unexpected panic %s", r)
					}
				}()
				tc.panickyFunc()
			})
		}
	})
}

func TestFeatureFlags(t *testing.T) {
	t.Parallel()
	n, err := New(Configuration{APIKey: "1234abcd1234abcd1234abcd1234abcd", AppVersion: "1.2.3", ReleaseStage: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()

	parent := n.WithFeatureFlag(context.Background(), "search", "control")
	child := n.WithFeatureFlag(parent, "search", "beta")
	child = n.WithFeatureFlag(child, "new-layout", "")
	restored := n.Deserialize(context.Background(), n.Serialize(child))
	want := []JSONFeatureFlag{{Name: "search", Variant: "beta"}, {Name: "new-layout"}}
	if got := getAttachedContextData(restored).FeatureFlags; !slices.Equal(got, want) {
		t.Fatalf("flags after serialization: got %v, want %v", got, want)
	}

	// Keep unrelated flags from Notify, but prefer the variant at the error site.
	ctx := n.WithFeatureFlag(parent, "sidebar", "large")
	report, _ := n.makeReport(ctx, Wrap(restored, errors.New("search failed")))
	want = []JSONFeatureFlag{{Name: "search", Variant: "beta"}, {Name: "sidebar", Variant: "large"}, {Name: "new-layout"}}
	if got := report.Events[0].FeatureFlags; !slices.Equal(got, want) {
		t.Errorf("flags in error report: got %v, want %v", got, want)
	}
	if got := getAttachedContextData(parent).FeatureFlags; !slices.Equal(got, []JSONFeatureFlag{{Name: "search", Variant: "control"}}) {
		t.Errorf("parent flags changed: %v", got)
	}
	if got := getAttachedContextData(ctx).FeatureFlags[0].Variant; got != "control" {
		t.Errorf("report changed the original variant to %q", got)
	}
}

func TestCtxSerialization(t *testing.T) {
	n, err := New(Configuration{APIKey: "1234abcd1234abcd1234abcd1234abcd", AppVersion: "1.2.3", ReleaseStage: "test"})

	ctx := context.Background()
	ctx = n.WithBreadcrumb(ctx, Breadcrumb{Name: "log event", Type: BCTypeLog, Metadata: map[string]interface{}{"msg": "ruh roh"}})
	ctx = n.WithMetadata(ctx, "app", map[string]interface{}{"nick": "charmander"})
	ctx = n.WithMetadatum(ctx, "app", "types", []string{"fire"})
	ctx = n.WithUser(ctx, User{ID: "qwpeoiub", Name: "charlie", Email: "charlie@pokemon.example.com"})
	ctx = n.WithBugsnagContext(ctx, "/pokemon?type=fire")

	t.Run("json serialization", func(t *testing.T) {
		b, _ := json.Marshal(getAttachedContextData(ctx))
		jsonassert.New(t).Assertf(string(b), `{
			"cx": "/pokemon?type=fire",
			"bc":[{"md":{"msg": "ruh roh"}, "ts":"<<PRESENCE>>", "na":"log event", "ty":4}],
			"us":{"email":"charlie@pokemon.example.com", "id":"qwpeoiub", "name":"charlie"},
			"md":{"app": {"nick": "charmander", "types": ["fire"]}}
		}`)
	})

	t.Run("serialize + deserialize yields the same data", func(t *testing.T) {
		if err != nil {
			t.Fatal(err)
		}
		ctx = n.Deserialize(context.Background(), n.Serialize(ctx))
		b, _ := json.Marshal(getAttachedContextData(ctx))
		jsonassert.New(t).Assertf(string(b), `{
			"cx": "/pokemon?type=fire",
			"bc":[{"md":{"msg": "ruh roh"}, "ts":"<<PRESENCE>>", "na":"log event", "ty":4}],
			"us":{"email":"charlie@pokemon.example.com", "id":"qwpeoiub", "name":"charlie"},
			"md":{"app": {"nick": "charmander", "types": ["fire"]}}
		}`)
	})
}

func TestUpdateFromCtx(t *testing.T) {
	t.Parallel()
	n, _ := New(Configuration{APIKey: "1234abcd1234abcd1234abcd1234abcd", AppVersion: "1.2.3", ReleaseStage: "test"})
	ctx := context.Background()
	ctx = n.WithBugsnagContext(ctx, "/pokemon?type=fire")
	ctx = n.WithBreadcrumb(ctx, Breadcrumb{
		Name:      "log event",
		Type:      BCTypeManual,
		Metadata:  map[string]interface{}{"msg": "ruh roh"},
		Timestamp: time.Now(),
	})
	ctx = n.WithUser(ctx, User{ID: "123", Name: "River Tam", Email: "river@serenity.space"})
	ctx = n.StartSession(ctx)
	ctx = n.WithMetadatum(ctx, "app", "nick", "charmander")
	ctx = n.WithMetadatum(ctx, "app", "types", []string{"fire"})

	got := jsonCtxData{}
	got.updateFromCtx(ctx, false)
	b, _ := json.Marshal(getAttachedContextData(ctx))
	jsonassert.New(t).Assertf(string(b), `{
		"cx": "/pokemon?type=fire",
		"bc":[{"md":{"msg": "ruh roh"}, "ts":"<<PRESENCE>>", "na":"log event", "ty":0}],
		"us":{"email":"river@serenity.space", "id":"123", "name":"River Tam"},
		"md":{"app": {"nick": "charmander", "types": ["fire"]}}
	}`)
}
