# AMQP Eventing (experimental)

Publish AAS, asset, Submodel, and PCN changes as CloudEvents over AMQP 1.0 from
AAS Repository, Submodel Repository, or AAS Environment. To try it locally,
use the [RabbitMQ example](../../examples/BaSyxAMQPExample/README.md).

## Enable AMQP

Apply database schema v1.2.1 or later using the configuration service. Provision
the destination in your broker before starting the application. For RabbitMQ 4,
create a durable queue named `basyx.events` and configure:

```yaml
general:
  externalUrl: https://example.com/api/v3
eventing:
  enabled: true
  format: cloudevents
  sinks: [amqp]
  outboxEnabled: true
  amqp:
    broker: amqps://rabbitmq.example.com:5671
    address: /queues/basyx.events
    usernameFile: /run/secrets/amqp-user
    passwordFile: /run/secrets/amqp-password
```

All three activation settings are required: `enabled`, `sinks`, and `outboxEnabled`.
AMQP may run alongside MQTT, Kafka, and the optional event feed. The public API
URL supplies the event source and hosted schema URLs; override them through
`eventing.sourceBaseUrl` and `eventing.schemaBaseUrl` when necessary.

## Connection settings

Settings below are under `eventing.amqp`. Environment variables use the prefix
`BASYX_EVENTING_AMQP_` followed by the suffix shown.

| Setting | Environment suffix | Default / behavior |
| --- | --- | --- |
| `broker` | `BROKER` | Required `amqp://host[:port]` or `amqps://host[:port]`; default ports 5672 and 5671. No embedded credentials, paths, queries, or fragments. |
| `address` | `ADDRESS` | Required AMQP target address. RabbitMQ 4 accepts `/queues/basyx.events` or `/exchanges/<exchange>/<routing-key>`. |
| `sinkId` | `SINK_ID` | `amqp`; stable delivery queue identifier. Replicas sharing a database use the same ID and broker destination. Other transports require distinct IDs. |
| `hostName` | `HOST_NAME` | Optional AMQP connection hostname. RabbitMQ selects a virtual host with `vhost:<name>`; empty uses the broker host. TLS verification always uses the broker's network hostname. |
| `username`, `password` | `USERNAME`, `PASSWORD` | Supply together for SASL PLAIN; omitted from effective configuration output. Without credentials, SASL is disabled. |
| `usernameFile`, `passwordFile` | `USERNAME_FILE`, `PASSWORD_FILE` | Mounted credential alternatives; trailing line endings are removed. |
| `caFile` | `CA_FILE` | Optional PEM CA bundle; otherwise system trust. Requires `amqps`. |
| `certificateFile`, `keyFile` | `CERTIFICATE_FILE`, `KEY_FILE` | PEM client certificate/key pair for mutual TLS. Requires `amqps`. |

Supply either a value or a file for each credential, and supply client certificate
and key together. `amqps` verifies certificates using TLS 1.2 or later. Use TLS
when transmitting passwords. Mutual TLS can accompany SASL PLAIN; SASL EXTERNAL
and AMQP 0-9-1 are not supported by this sink.

Broker ACLs control publication and consumption; HTTP authorization does not
filter broker subscribers. RabbitMQ queue targets require write permission to
the default exchange. BaSyx does not create queues, exchanges, or bindings.

## Consume events

The sink implements the
[CloudEvents AMQP 1.0 structured JSON binding v1.0.2](https://github.com/cloudevents/spec/blob/v1.0.2/cloudevents/bindings/amqp-protocol-binding.md).
The AMQP data section contains the unchanged JSON envelope, with message
content type `application/cloudevents+json` and the durable header set to true.
The envelope's `datacontenttype` remains `application/json`.

Filter by `type` or `subject`. Change payloads identify affected models; PCN
payloads contain the new record's value-only representation. `dataschema` links
to the payload schema hosted by BaSyx, including when the event feed is disabled.

For example, inside a Go application with a caller-provided `ctx`, the
`github.com/Azure/go-amqp` client can consume the example queue:

```go
conn, err := amqp.Dial(ctx, "amqp://localhost:5672", &amqp.ConnOptions{
    SASLType: amqp.SASLTypePlain("basyx", "basyx-demo"),
})
if err != nil { return err }
defer conn.Close()
session, err := conn.NewSession(ctx, nil)
if err != nil { return err }
receiver, err := session.NewReceiver(ctx, "/queues/basyx.events", nil)
if err != nil { return err }
message, err := receiver.Receive(ctx, nil)
if err != nil { return err }
// Decode message.GetData(), process the CloudEvent, then acknowledge success.
if err := processCloudEvent(message.GetData()); err != nil { return err }
return receiver.AcceptMessage(ctx, message)
```

Queue consumers share work. For independent subscribers, publish to an exchange
and provision a separate bound queue for each application.

## Delivery and operation

Delivery is at least once: deduplicate using CloudEvents ID. BaSyx preserves the
existing outbox order per entity; there is no global order. Consumer concurrency,
redelivery, and ambiguous acknowledgements can affect observed processing order.

Only an AMQP `Accepted` outcome clears an outbox entry. Rejected, released
(unroutable), modified, and failed deliveries remain pending for retry. Broker
acceptance is separate from downstream consumer processing. Durable messages
require suitable durable queues and broker replication for your durability needs.

Each backend instance opens one shared AMQP connection per enabled sink in
the background at startup. The connection appears in RabbitMQ's Connections
tab even with an empty outbox. BaSyx opens sender links only when it has an
event to deliver. A connected broker does not guarantee that the destination
exists or accepts messages.

Invalid local settings fail startup. Broker outages do not prevent startup or
model writes. BaSyx reconnects even when there are no pending events. After
a disconnect or a failed connection attempt, retries use exponential backoff
with jitter, starting at one second and capped at one minute. Workers pause
before claiming new rows during backoff. Workers that already claimed a row
may still record a failed attempt.

Connection establishment is bounded to five seconds and delivery attempts to
ten seconds, or an earlier caller deadline.

A rejected destination such as a missing queue uses the row's retry schedule.
It does not pause other destinations on a healthy connection. Oversized
messages that exceed the negotiated link limit return `AMQP-PUBLISH-SIZE`.
The next attempt attaches a fresh sender to pick up any new limit.

If a timeout interrupts a send, BaSyx detaches the sender before retrying.
This prevents a new message from continuing an unfinished transfer. The
connection stays open unless the broker fails to acknowledge the detach
within one second. Waiting for link credit creates no outstanding receipt.

A timeout while waiting for confirmation keeps the sender and connection
open. The publisher counts the delivery until the broker settles it.
An interrupted transfer may leave an unsettled delivery ID without a receipt.
BaSyx counts those IDs conservatively until the session ends. This includes
credit timeouts for messages that could span multiple frames, since the
client cannot tell whether the first frame was sent.
At 64 unconfirmed deliveries, BaSyx closes the connection to release the AMQP
session's retained state and reconnects in the background. An event may
have reached the broker before a timeout, so retries can produce duplicates.

Pending events stay in PostgreSQL without expiry and retry indefinitely. Allow
capacity for the expected outage; a failed event delays later events for the same
entity. Missing destinations, access denial, and oversized messages require
operator correction. Align broker message-size limits with PCN payload sizes.

Drain pending deliveries before changing broker, sink ID, or destination.
Destinations are stored with queued events; restarting does not rewrite them.
Reenabling the same sink resumes its queue. For a wrong address, see
[Recover pending deliveries](#recover-pending-deliveries-after-correcting-an-address).

Use existing OpenTelemetry metrics, filtered by sink ID:

- `basyx.eventing.broker.connected`: 1 while connected to the broker, otherwise 0.
- `basyx.eventing.pending`: queued deliveries.
- `basyx.eventing.pending.oldest.age`: oldest pending event age in seconds.
- `basyx.eventing.delivery.failures`: failed attempts or worker database errors.

## Recover pending deliveries after correcting an address

Changing `BASYX_EVENTING_AMQP_ADDRESS` affects new events. To recover events
queued with the wrong address, provision the correct destination, fix the
configuration on all replicas and keep the original sink ID. Check that the
new destination's consumers may receive the old events. A retry can deliver
a duplicate if the original acknowledgement was lost.

Build the command from the same version as the backend. Older binaries
can change deliveries while a worker is sending them. From the repository
root, run the following command.

```sh
go build -o amqpoutbox ./cmd/amqpoutbox
```

Set `BASYX_OUTBOX_DSN` in the operator's environment to the
PostgreSQL connection string for the affected backend. Use a protected secret
source and verify the database and schema before proceeding. The command uses
database privileges directly. Grant only the permissions needed on
`event_outbox` to a trusted operator.

- All commands need `SELECT (sink_id, routing, seq, event_id, attempts)`.
- Retry and discard also need `SELECT (claim_id, next_attempt_at)`.
- Retry also needs `UPDATE (routing, attempts, next_attempt_at, claim_id)`.
- Discard also needs `DELETE`. This privilege allows deleting any row in the
  table, so keep it separate from the retry role.

For example, preview rows for the default sink ID `amqp` and the old RabbitMQ
address, then schedule them for the corrected queue.

```sh
./amqpoutbox preview amqp /queues/missing
./amqpoutbox retry amqp /queues/missing /queues/basyx.events
```

Each command lists up to 100 matching deliveries in sequence order, including
events that have not yet been attempted. Check the event IDs and both addresses.
For a batch of three, type `RETRY 3` at the prompt. Retry resets the attempt
count and makes the events due immediately. The normal worker delivers them
with their original IDs, payloads and per-entity order. The `Committed` message
confirms the database change. Check the broker for delivery. If no rows match,
the command exits successfully without prompting or writing.

To permanently drop the selected deliveries, use the separate discard command.

```sh
./amqpoutbox discard amqp /queues/missing
```

Review the loss count and type the exact phrase shown, for example `DISCARD 3`.
Press Enter without a phrase to cancel. No transaction stays open at the
prompt. The command cancels the entire batch if a selected delivery is
actively claimed, removed or rerouted when you confirm. New arrivals stay
untouched. After a worker crash, a claim expires 30 seconds after it began.
Preview again after a conflict or if more rows remain. A rare address can
require a scan of the outbox. Both the preview and the write have a
30-second timeout.
