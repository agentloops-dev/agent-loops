---
name: 10355-no-kafka-disk-event-transport
description: Alex 2026-12-23 (#10355) - no real Kafka; project events travel on a disk log in the control plane's store
metadata:
  type: project
---

Alex, 2026-12-23: "I dont want any real Kafka. Use a disk store, create a new abstraction if needed." The project event transport is the `projectEventTransport` interface in `Go/internal/controlplane/eventtransport.go`; `storeEventTransport` keeps a log per partition (8, 1024 events each) and conditional-write cursor checkpoints with a 30 s lease in the existing `store.Store`. franz-go, `ProjectEventKafkaConfig` and the `AGENTS_CONTROL_EVENT_KAFKA_*` settings are gone; `Config.ProjectEvents` turns the transport on.

**Why:** Alex wants no broker to run or pay for; the control plane's store is already shared by its copies.
**How to apply:** do not add Kafka, NATS or another broker client for events; a new backend goes behind the interface and must pass the conformance tests in `eventtransport_test.go`. Contract: durable cursor, new partition starts at first retained event, expired checkpoint stops consumption, one run per event across copies.
