package device

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/accessibility"
	"github.com/swipt-automation/swipt/internal/fault"
)

// UIKit dropped touches during a presentation while the accessibility hit test
// already reached the element, and took them again shortly before the
// animation count, which covers every animation of the process, reached zero
// (iPadOS 27.3 24C5037i).
const animationLimit = 1500 * time.Millisecond

type Aim struct {
	Element string
	Point   Point
	Secure  bool
}

func (a Aim) String() string {
	if a.Point == (Point{}) {
		return a.Element
	}
	return a.Element + " at " + pointText(a.Point)
}

func (p *Phone) Tap(ctx context.Context, ref string, timeout time.Duration) error {
	return p.aimed(ctx, ref, timeout, "tap", func(ctx context.Context, s *axSession, _ *PhoneNode, at Point) error {
		return s.tap(ctx, at)
	})
}

func (p *Phone) SetText(ctx context.Context, ref, text string, timeout time.Duration) error {
	return p.aimed(ctx, ref, timeout, "setText", func(ctx context.Context, s *axSession, node *PhoneNode, at Point) error {
		return s.setText(ctx, node, at, text)
	})
}

func (p *Phone) aimed(ctx context.Context, ref string, timeout time.Duration, name string, act func(ctx context.Context, s *axSession, node *PhoneNode, at Point) error) error {
	c, ctx, done, err := p.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if err = p.requireScreen(ctx, c); err != nil {
		return err
	}
	geometry, err := c.readGeometry(ctx)
	if err != nil {
		return err
	}
	started := time.Now()
	s := &axSession{phone: p, conn: c, geometry: geometry, settled: started.Add(animationLimit)}
	var deadline time.Time
	if timeout >= 0 {
		deadline = started.Add(timeout)
	}
	hold := c.ax.hold()
	defer hold()
	changed, stop := c.events.watch(true)
	defer stop()
	var delay time.Duration
	var waited string
	for attempt := 1; ; attempt++ {
		var pending string
		if s.grant, err = p.connection.input.acquire(ctx, c); err != nil {
			return err
		}
		err = c.ax.do(ctx, true, 0, func(ctx context.Context, client *accessibility.Client) error {
			s.client = client
			node, err := p.element(c, ref)
			if err != nil {
				return err
			}
			at, reason, err := s.aim(ctx, node)
			if err != nil || reason != "" {
				pending = reason
				return err
			}
			s.target.Point = at
			return act(ctx, s, node, at)
		})
		s.grant.release()
		if errors.Is(err, fault.ErrNotAnswering) {
			pending, err = err.Error(), nil
		}
		if err != nil || pending == "" {
			detail := s.target.String() + ", attempt " + strconv.Itoa(attempt)
			if waited != "" {
				detail += ", after " + waited
			}
			p.connection.trace(started, name+".element", detail, time.Since(started))
			break
		}
		waited = pending
		delay = min(max(delay*2, pollFirst), pollLongest)
		if s.animating {
			delay = pollFirst
		}
		if !s.animating && !deadline.IsZero() && time.Now().After(deadline) {
			p.connection.trace(started, name+".refused", pending, time.Since(started))
			if timeout == 0 {
				return E.Extend(fault.ErrTimeout, pending)
			}
			return E.Extend(fault.ErrTimeout, pending, "; gave up after ", timeout)
		}
		wait := delay
		if !s.animating && !deadline.IsZero() {
			wait = min(wait, time.Until(deadline))
		}
		timer := time.NewTimer(wait)
		if s.animating {
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		} else {
			select {
			case <-changed:
				delay = 0
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		}
		timer.Stop()
		if s.stale {
			if _, err = p.read(ctx, c, s.reread); err != nil {
				return err
			}
		}
	}
	if s.acted {
		c.events.publish(Event{Kind: EventInput})
		c.front.acted()
	}
	return err
}

func (s *axSession) aim(ctx context.Context, target *PhoneNode) (Point, string, error) {
	if err := s.origin.checkNode(target.AX); err != nil {
		return Point{}, "", err
	}
	name := describeElement(target.AX)
	if target.AX.Label == "" && target.AX.Identifier == "" && target.AX.Value == "" && s.origin.name != "" {
		name = s.origin.name
	}
	s.target = Aim{Element: name, Point: target.Point, Secure: target.AX.Secure()}
	s.animating, s.stale = false, false
	s.reread = SnapshotOptions{Depth: target.model.read.Depth, Within: target.model.read.Within}
	if !target.HasFrame() {
		return Point{}, "", E.New(name, " has no position on the screen; perform one of its actions instead")
	}
	s.stale = true
	switch {
	case !target.AX.Enabled:
		return Point{}, name + " is disabled", nil
	case !target.Shown():
		return Point{}, name + " is off the screen", nil
	case target.Covered:
		return Point{}, name + " is covered", nil
	}
	s.stale = false
	at := target.Point
	batch := &accessibility.Batch{}
	mapped := batch.Mapped(target.AX)
	attributes := batch.Attributes(target.AX)
	hit := batch.HitTest(s.geometry.digitizer(at), s.geometry.display.ID)
	animating := batch.AnimationsInProgress(target.AX)
	if err := s.client.Run(ctx, batch); err != nil {
		return Point{}, "", err
	}
	switch {
	case mapped.Code == 0 && !mapped.Value:
		return Point{}, name + " is gone", nil
	case mapped.Code != 0 || attributes.Code != 0:
		return Point{}, name + " did not answer", nil
	}
	fresh := attributes.Value
	if err := s.origin.checkLive(fresh); err != nil {
		return Point{}, "", err
	}
	if fresh.Label != "" || fresh.Identifier != "" || fresh.Value != "" {
		name = describeElement(fresh)
	}
	s.target.Element, s.target.Secure = name, fresh.Secure()
	previous := s.previous
	s.previous = fresh.Frame
	switch {
	case !fresh.Enabled:
		return Point{}, name + " is disabled", nil
	case previous != nil && !nearFrame(fresh.Frame, previous):
		return Point{}, name + " is moving", nil
	}
	if animating.Code == 0 && animating.Value && time.Now().Before(s.settled) {
		s.animating = true
		return Point{}, name + " is animating", nil
	}
	if fresh.Frame != nil {
		rect := target.space.rect(*fresh.Frame)
		shown := rect.Intersect(Rect{Width: s.geometry.Width, Height: s.geometry.Height})
		if !rect.Empty() && shown.Empty() {
			s.stale = true
			return Point{}, name + " is off the screen, at " + pointText(Point{rect.X, rect.Y}) + " sized " + pointText(Point{rect.Width, rect.Height}), nil
		}
		if !rect.Empty() && !rect.Contains(at) {
			at = shown.Center()
			again := &accessibility.Batch{}
			hit = again.HitTest(s.geometry.digitizer(at), s.geometry.display.ID)
			if err := s.client.Run(ctx, again); err != nil {
				return Point{}, "", err
			}
		}
	}
	if hit.Code != 0 {
		s.missed(target)
		return Point{}, "the device does not tell which element is at " + pointText(at), nil
	}
	var reached accessibility.Element
	node := target.model.Node(hit.Value.Ref)
	switch {
	case hit.Value.Ref == target.AX.Ref, node != nil && (target.Contains(node) || node.AX.AccessibilityElement && node.Contains(target)):
		return at, "", nil
	case node != nil:
		reached = node.AX
	default:
		inside, known, err := s.inside(ctx, target, attributes.Value.Frame, hit.Value)
		if err != nil {
			return Point{}, "", err
		}
		if inside {
			return at, "", nil
		}
		read := &accessibility.Batch{}
		element := read.Attributes(hit.Value)
		if err = s.client.Run(ctx, read); err != nil {
			return Point{}, "", err
		}
		if !known && target.model.read.Within == "" && element.Code == 0 && sameWindow(target, element.Value) {
			return at, "", nil
		}
		reached = element.Value
	}
	if target.Inert {
		return Point{}, name + " is behind a modal view, as a sheet or an alert", nil
	}
	s.missed(target)
	reason := "a tap at " + pointText(at) + " would reach " + describeElement(reached) + " of " + s.process(ctx, reached.Ref.PID) + ", not " + name +
		" of " + s.process(ctx, target.AX.Ref.PID)
	if reached.Ref.PID == target.AX.Ref.PID {
		reason += "; input.tap at the element's point taps there regardless"
	}
	return Point{}, reason, nil
}

func (s *axSession) missed(target *PhoneNode) {
	if target.space.transform != nil && !s.measured {
		s.measured, s.stale = true, true
		s.conn.placed.Store(nil)
	}
}

func (s *axSession) process(ctx context.Context, pid uint64) string {
	text := "process " + strconv.FormatUint(pid, 10)
	bundleID := s.conn.front.driver.bundleOf(pid)
	if springboard, err := s.conn.springboardPID(ctx); bundleID == "" && err == nil && pid == springboard {
		bundleID = springboardBundleID
	}
	if bundleID == "" {
		return text
	}
	return bundleID + " (" + text + ")"
}

// A table cell is listed as a UITableViewCellAccessibilityElement. After
// scrollToVisible brought a cell on the screen, the hit test answered its
// UITableTextAccessibilityElement, whose parent was the cell itself, a
// PSTableCell of the same frame that is not listed, and then the table view
// (iOS 17.3.1 21D61).
func (s *axSession) inside(ctx context.Context, target *PhoneNode, frame *accessibility.LayoutFrame, hit accessibility.Element) (inside, known bool, err error) {
	current := hit
	var sameFrame bool
	for range accessibility.MaxDepth + 1 {
		if node := target.model.Node(current.Ref); node != nil {
			return target.Contains(node) || (node.AX.AccessibilityElement || sameFrame) && node.Contains(target), true, nil
		}
		batch := &accessibility.Batch{}
		parent := batch.Parent(current)
		attributes := batch.Attributes(current)
		if err = s.client.Run(ctx, batch); err != nil {
			return false, false, err
		}
		sameFrame = sameFrame || attributes.Code == 0 && nearFrame(attributes.Value.Frame, frame)
		if parent.Code != 0 || parent.Value.Application() {
			return false, false, nil
		}
		current = parent.Value
	}
	return false, false, nil
}

func sameWindow(target *PhoneNode, hit accessibility.Element) bool {
	context := hit.Context
	if node := target.model.Node(hit.Ref); node != nil {
		context = node.context()
	}
	if own := target.context(); context != 0 && own != 0 {
		return context == own
	}
	return hit.Ref.PID == target.AX.Ref.PID
}

func nearFrame(first, second *accessibility.LayoutFrame) bool {
	if first == nil || second == nil {
		return first == second
	}
	return math.Abs(first.X-second.X) < 1 && math.Abs(first.Y-second.Y) < 1 && math.Abs(first.Width-second.Width) < 1 && math.Abs(first.Height-second.Height) < 1
}

// AXPTranslator_iOS caches translation objects by (pid, AXUIElement uid) in
// translationCache and backTranslationCache (24B91020
// AccessibilityPlatformTranslation -[AXPTranslator_iOS
// translationObjectFromPlatformElement:] 0x252207f40,
// -[AXPTranslator_iOS createPlatformElementFromTranslationObject:]
// 0x252207d50), so a freed element's object ID resolves to a new element that
// reuses its address.
type targetIdentity struct {
	live       bool
	class      string
	typ        uint64
	identifier string
	label      string
	name       string
}

func (id *targetIdentity) checkNode(element accessibility.Element) error {
	if id.name == "" {
		*id = targetIdentity{
			class:      element.Class,
			typ:        element.Type,
			identifier: element.Identifier,
			label:      strings.TrimSpace(PlainText(element.Label)),
			name:       describeElement(element),
		}
		return nil
	}
	if !id.matches(element, false) {
		return id.replacedError(element)
	}
	if id.class == "" {
		id.class = element.Class
	}
	if id.typ == 0 {
		id.typ = element.Type
	}
	if !id.live {
		if id.identifier == "" {
			id.identifier = element.Identifier
		}
		if id.label == "" {
			id.label = strings.TrimSpace(PlainText(element.Label))
		}
		if element.Label != "" || element.Identifier != "" || element.Value != "" {
			id.name = describeElement(element)
		}
	}
	return nil
}

func (id *targetIdentity) checkLive(element accessibility.Element) error {
	if !id.matches(element, true) {
		return id.replacedError(element)
	}
	if !id.live {
		id.live = true
		if id.typ == 0 {
			id.typ = element.Type
		}
		if id.identifier == "" {
			id.identifier = element.Identifier
		}
		if id.label == "" {
			id.label = strings.TrimSpace(PlainText(element.Label))
		}
		if element.Label != "" || element.Identifier != "" || element.Value != "" || id.name == "an unlabeled element" {
			id.name = describeElement(element)
		}
	}
	return nil
}

func (id *targetIdentity) matches(element accessibility.Element, complete bool) bool {
	if id.class != "" && element.Class != "" && element.Class != id.class {
		return false
	}
	if id.typ != 0 && element.Type != 0 && element.Type != id.typ {
		return false
	}
	if id.identifier != "" {
		if complete || element.Identifier != "" {
			return element.Identifier == id.identifier
		}
		return true
	}
	if id.live && element.Identifier != "" {
		return false
	}
	label := strings.TrimSpace(PlainText(element.Label))
	if id.label != "" {
		if complete || label != "" {
			return label == id.label
		}
		return true
	}
	return !id.live || label == ""
}

func (id *targetIdentity) replacedError(element accessibility.Element) error {
	if described := describeElement(element); described != id.name {
		return E.Extend(fault.ErrNotFound, id.name, " is gone; its reference now points to ", described, "; read the screen again")
	}
	return E.Extend(fault.ErrNotFound, id.name, " is gone; its reference now points to another element; read the screen again")
}
