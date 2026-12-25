package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice"
	"github.com/swipt-automation/swipt/internal/fault"
)

// pymobiledevice3 reads the IORegistry over RSD through this shim
// (pymobiledevice3 9537c0a, pymobiledevice3/services/diagnostics.py).
const serviceName = "com.apple.mobile.diagnostics_relay.shim.remote"

const servicePlane = "IOService"

var errPropertiesWithheld = E.Extend(fault.ErrUnsupported, "iOS does not send the properties of this IORegistry entry")

type Matching struct {
	Plane     string `json:"plane"`
	ClassName string `json:"className,omitempty"`
	Name      string `json:"name,omitempty"`
	ID        uint64 `json:"id,omitempty"`
}

type ServiceState struct {
	Registered bool `json:"registered"`
	Matched    bool `json:"matched"`
	Active     bool `json:"active"`
	Busy       int  `json:"busy"`
}

type RegistryEntry struct {
	Name         string        `json:"name"`
	ClassName    string        `json:"className"`
	Superclasses []string      `json:"superclasses"`
	Path         []string      `json:"path"`
	State        *ServiceState `json:"state,omitempty"`
	Matching     *Matching     `json:"matching,omitempty"`
}

type reply[T any] struct {
	Status      string
	Diagnostics struct {
		IORegistry T
	}
}

// The relay answers a class or a name with IOServiceGetMatchingService, and
// exits without a reply when the properties hold a set (iOS 27.4 24D5036l).
func IORegistryProperties(ctx context.Context, device *coredevice.Device, matching Matching) (map[string]any, error) {
	request := map[string]any{"Request": "IORegistry"}
	switch {
	case matching.Plane == servicePlane && matching.ClassName != "" && matching.Name == "":
		request["EntryClass"] = matching.ClassName
	case matching.Plane == servicePlane && matching.ClassName == "" && matching.Name != "":
		request["EntryName"] = matching.Name
	default:
		entries, err := IORegistryEntries(ctx, device, matching)
		if err != nil || len(entries) == 0 {
			return nil, err
		}
		if entries[0].Matching == nil {
			return nil, errPropertiesWithheld
		}
		return IORegistryProperties(ctx, device, *entries[0].Matching)
	}
	var answer reply[map[string]any]
	err := device.Query(ctx, serviceName, request, &answer)
	if errors.Is(err, coredevice.ErrNoReply) {
		return nil, errPropertiesWithheld
	}
	if err == nil && answer.Status != "Success" {
		err = E.New(answer.Status)
	}
	if err != nil {
		return nil, E.Cause(err, "read the IORegistry")
	}
	return answer.Diagnostics.IORegistry, nil
}

type node struct {
	Name        string `plist:"name"`
	ClassName   string `plist:"className"`
	Inheritance string `plist:"inheritance"`
	State       string `plist:"state"`
	Children    []node `plist:"children"`
}

// The relay writes the classes from the root one to that of the entry (iOS 27.4
// 24D5036l, mobile_diagnostics_relay 0x10000ffe8..0x100010064).
func (n *node) classes() []string {
	classes := strings.Split(n.Inheritance, " : ")
	slices.Reverse(classes)
	return classes
}

func (n *node) service() bool {
	return slices.Contains(n.classes(), "IOService")
}

// The relay writes only the retain count for an entry that is not a service, and
// a ! before each flag that is not set (iOS 27.4 24D5036l, mobile_diagnostics_relay
// 0x1000100d8..0x1000101e0).
func (n *node) state() (*ServiceState, error) {
	if !n.service() {
		return nil, nil
	}
	var registered, matched, active string
	var busy int
	_, err := fmt.Sscanf(n.State, "%s %s %s busy %d,", &registered, &matched, &active, &busy)
	if err != nil {
		return nil, E.Cause(err, "parse the IORegistry state ", strconv.Quote(n.State))
	}
	return &ServiceState{
		Registered: registered == "registered,", Matched: matched == "matched,", Active: active == "active,", Busy: busy,
	}, nil
}

func (n *node) walk(path []string, visit func(n *node, path []string)) {
	path = append(slices.Clone(path), n.Name)
	visit(n, path)
	for index := range n.Children {
		n.Children[index].walk(path, visit)
	}
}

func IORegistryEntries(ctx context.Context, device *coredevice.Device, matching Matching) ([]RegistryEntry, error) {
	root, err := registryTree(ctx, device, matching.Plane)
	if err != nil {
		return nil, err
	}
	services := root
	if matching.Plane != servicePlane {
		services, err = registryTree(ctx, device, servicePlane)
		if err != nil {
			return nil, err
		}
	}
	byClass, byName := make(map[string][]*node), make(map[string][]*node)
	services.walk(nil, func(n *node, _ []string) {
		// IOKit matches only services in the matched state.
		if !n.service() || strings.Contains(n.State, "!matched") {
			return
		}
		byName[n.Name] = append(byName[n.Name], n)
		for _, class := range n.classes() {
			byClass[class] = append(byClass[class], n)
		}
	})
	entries := []RegistryEntry{}
	root.walk(nil, func(n *node, path []string) {
		classes := n.classes()
		if matching.Name != "" && n.Name != matching.Name || matching.ClassName != "" && !slices.Contains(classes, matching.ClassName) {
			return
		}
		state, stateErr := n.state()
		if stateErr != nil {
			err = stateErr
			return
		}
		entry := RegistryEntry{Name: n.Name, ClassName: n.ClassName, Superclasses: classes[1:], Path: path, State: state}
		alone := func(matched []*node) bool {
			return len(matched) == 1 && matched[0].Name == n.Name && matched[0].ClassName == n.ClassName
		}
		switch {
		case alone(byClass[n.ClassName]):
			entry.Matching = &Matching{Plane: servicePlane, ClassName: n.ClassName}
		case alone(byName[n.Name]):
			entry.Matching = &Matching{Plane: servicePlane, Name: n.Name}
		}
		entries = append(entries, entry)
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// The relay of iOS 17 answers an empty tree, because it leaves out an entry
// without a location, such as the root (iOS 17.3.1 21D61,
// mobile_diagnostics_relay 0x1000051ac..0x1000051d4).
func registryTree(ctx context.Context, device *coredevice.Device, plane string) (*node, error) {
	var answer reply[node]
	err := device.Query(ctx, serviceName, map[string]any{"Request": "IORegistry", "CurrentPlane": plane}, &answer)
	if err != nil {
		return nil, E.Cause(err, "list the IORegistry")
	}
	root := &answer.Diagnostics.IORegistry
	if len(root.Children) == 0 {
		return nil, E.Extend(fault.ErrUnsupported, "iOS does not list the IORegistry plane ", plane)
	}
	return root, nil
}
