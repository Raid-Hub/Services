# PGCR follow-up delivery reliability

## Finding

The available evidence does not establish that any stored raid has missed a follow-up, but it also cannot establish that none have. The issue reports about 638,000 matching successful cheat-check and subscription-refresh publishes over the preceding 30 days and no recorded publish errors. That is useful evidence against frequent failures, but the production query and underlying delivery records are not included here, and a successful publish call is not a broker confirmation. The count also does not establish delivery of player crawls or character fills, or that downstream work completed.

## What the code does

- [`StorePGCR`](../lib/services/instance_storage/orchestrator.go) commits Postgres before publishing follow-up messages. It ignores the returned error from each publish. A duplicate raid returns before these publishes, so retrying the storage operation cannot recover a follow-up omitted after the original commit.
- The publisher [`retries timeout and connection errors`](../lib/messaging/publishing/publisher.go) and records failed calls as `PUBLISH_FAILED` log entries and `publishing_operations_total{status="error"}`. Marshal failures are logged separately as `PUBLISH_MARSHAL_FAILED`. Therefore publish errors are logged and counted, but successful publish metrics do not prove broker acceptance or downstream completion.
- RabbitMQ and the publisher channel are initialized once through startup retry loops ([`rabbit`](../lib/messaging/rabbit/singleton.go), [`publisher`](../lib/messaging/publishing/singleton.go), [`InitAsync`](../lib/utils/singleton/init.go)). There is no channel or connection recreation after a successful initialization. If the connection drops, publishes use the old channel; retries do not reconnect it.
- The instance-store worker treats a storage error as a missed-PGCR log entry and returns success to its queue worker ([`instance_store.go`](../lib/messaging/queue-workers/instance_store.go)). This is separate from follow-up publish errors, which never reach the worker.

## Recommendation

Do not add a transactional outbox based only on the evidence currently available; no missed follow-up has been demonstrated, and the reported volume has no recorded publish errors. The code does have a real recovery gap: after the database commit, an ignored publish failure can leave follow-up work absent, and the duplicate fast path will not republish it.

Follow-up issue: none has been filed as part of this investigation. If stronger delivery guarantees are required, create a separate issue to design durable tracking and recovery for the post-commit follow-ups. An outbox is the clearest option for guaranteeing that committed raids retain publishable work; a periodic reconciliation job would first need an authoritative way to tell which follow-ups are missing.
