//go:build darwin && cgo

package dnssd

/*
#include <stdlib.h>
#include "dnssd.h"
*/
import "C"

import (
	"context"
	"errors"
	"math"
	"runtime/cgo"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	E "github.com/sagernet/sing/common/exceptions"

	"golang.org/x/sys/unix"
)

const (
	minRetryDelay = time.Second
	maxRetryDelay = time.Minute
)

type Error int32

func (e Error) Error() string {
	return "dnssd: error " + strconv.Itoa(int(e))
}

func check(code C.DNSServiceErrorType) error {
	if code == C.kDNSServiceErr_NoError {
		return nil
	}
	return Error(code)
}

type Advertisement struct {
	name        string
	serviceType string
	port        uint16
	record      []byte
	handle      cgo.Handle
	ready       chan error
	replyErr    error
	retryDelay  time.Duration
	wake        [2]int
	done        chan struct{}
	closeOnce   sync.Once
}

func (a *Advertisement) register() (C.DNSServiceRef, error) {
	var connection C.DNSServiceRef
	if err := check(C.DNSServiceCreateConnection(&connection)); err != nil {
		return nil, E.Cause(err, "dnssd: connect")
	}
	cName, cType := C.CString(a.name), C.CString(a.serviceType)
	defer C.free(unsafe.Pointer(cName))
	defer C.free(unsafe.Pointer(cType))
	var recordPointer unsafe.Pointer
	if len(a.record) > 0 {
		recordPointer = unsafe.Pointer(&a.record[0])
	}
	var ref C.DNSServiceRef
	err := check(C.swipt_dnssd_register(connection, &ref, cName, cType, C.uint16_t(a.port), C.uint16_t(len(a.record)), recordPointer, C.uintptr_t(a.handle)))
	if err != nil {
		C.DNSServiceRefDeallocate(connection)
		return nil, E.Cause(err, "dnssd: register ", a.serviceType)
	}
	return connection, nil
}

func (a *Advertisement) keep() {
	defer close(a.done)
	for {
		connection, err := a.register()
		if err == nil {
			err = a.pump(connection)
			C.DNSServiceRefDeallocate(connection)
			if err == nil {
				return
			}
			err = E.Cause(err, "dnssd: register ", a.serviceType)
		}
		// Advertise reports startup failures. Only retry after the first successful reply.
		if a.ready != nil {
			a.ready <- err
			return
		}
		if a.closedWithin(a.retryDelay) {
			return
		}
		a.retryDelay = min(a.retryDelay*2, maxRetryDelay)
	}
}

func (a *Advertisement) pump(connection C.DNSServiceRef) error {
	a.replyErr = nil
	fd := int32(C.DNSServiceRefSockFD(connection))
	wake := int32(a.wake[0])
	for {
		fds := []unix.PollFd{
			{Fd: fd, Events: unix.POLLIN},
			{Fd: wake, Events: unix.POLLIN},
		}
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return E.Cause(err, "dnssd: poll")
		}
		if fds[1].Revents != 0 {
			return nil
		}
		if fds[0].Revents == 0 {
			continue
		}
		if err = check(C.DNSServiceProcessResult(connection)); err != nil {
			return err
		}
		if a.replyErr != nil {
			return a.replyErr
		}
	}
}

func (a *Advertisement) closedWithin(delay time.Duration) bool {
	fds := []unix.PollFd{{Fd: int32(a.wake[0]), Events: unix.POLLIN}}
	deadline := time.Now().Add(delay)
	for {
		count, err := unix.Poll(fds, int(max(time.Until(deadline), 0).Milliseconds()))
		if !errors.Is(err, unix.EINTR) {
			return count > 0
		}
	}
}

//export swiptDNSSDRegistered
func swiptDNSSDRegistered(ref C.DNSServiceRef, flags C.DNSServiceFlags, code C.DNSServiceErrorType, name *C.char, serviceType *C.char, domain *C.char, context unsafe.Pointer) {
	// DNSServiceProcessResult invokes this callback synchronously on the pump goroutine.
	a := cgo.Handle(uintptr(context)).Value().(*Advertisement)
	if code != C.kDNSServiceErr_NoError {
		a.replyErr = Error(code)
		return
	}
	a.retryDelay = minRetryDelay
	if a.ready != nil {
		a.ready <- nil
		a.ready = nil
	}
}

func encodeTXT(txt map[string]string) ([]byte, error) {
	var record []byte
	for key, value := range txt {
		item := key + "=" + value
		if len(item) > math.MaxUint8 {
			return nil, E.New("dnssd: the TXT entry ", key, " is longer than ", math.MaxUint8, " bytes")
		}
		record = append(append(record, byte(len(item))), item...)
	}
	if len(record) > math.MaxUint16 {
		return nil, E.New("dnssd: the TXT record is longer than ", math.MaxUint16, " bytes")
	}
	return record, nil
}

func Advertise(ctx context.Context, name string, serviceType string, port uint16, txt map[string]string) (*Advertisement, error) {
	record, err := encodeTXT(txt)
	if err != nil {
		return nil, err
	}
	ready := make(chan error, 1)
	a := &Advertisement{
		name:        name,
		serviceType: serviceType,
		port:        port,
		record:      record,
		ready:       ready,
		done:        make(chan struct{}),
	}
	syscall.ForkLock.RLock()
	if err = unix.Pipe(a.wake[:]); err == nil {
		unix.CloseOnExec(a.wake[0])
		unix.CloseOnExec(a.wake[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, E.Cause(err, "dnssd: pipe")
	}
	a.handle = cgo.NewHandle(a)
	go a.keep()
	select {
	case err = <-ready:
	case <-ctx.Done():
		a.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *Advertisement) Close() {
	a.closeOnce.Do(func() {
		_ = unix.Close(a.wake[1])
		<-a.done
		_ = unix.Close(a.wake[0])
		a.handle.Delete()
	})
}
