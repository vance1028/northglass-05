# Cold-Chain Slot Coordination Service (China–Europe Arctic Express)

A self-contained Go backend that coordinates temperature-sensitive cargo slot
allocation across the China–Europe Arctic Express route. It models the workflow
between new-energy exporters (cargo owners), Haijie Shipping slot dispatchers,
Ningbo–Zhoushan (Chuanshan) port consolidation coordinators, reefer
temperature-control service providers, and Rotterdam destination-port customs
agents.

## Purpose

The service implements the end-to-end cold-chain slot collaboration workflow:

- **Slot locking & deposit** — a cargo owner locks a slot and must pay the
  deposit within 24 hours; otherwise the slot is auto-released for waitlisted
  owners.
- **Dangerous-goods segregation** — energy-storage cabinets (储能柜) and power
  batteries (动力电池) are stowed in separate cabins per IMDG isolation rules.
- **Waitlist by deposit time** — when multiple cargo owners compete for
  released slots, they are served strictly in deposit-arrival order.
- **Pre-cooling & temperature curve** — temperature-controlled cabinets must
  complete pre-cooling and upload the full temperature curve at least 48 hours
  before departure.
- **In-transit monitoring** — any reefer deviating ≥ 2 °C from set point for 30
  continuous minutes triggers a bidirectional alert (captain + cargo owner);
  the backup unit auto-engages and backfills missing temperature records.
- **Delay reassignment** — when weather or ice delays a voyage, affected
  containers are reassigned to the next sailing (or the Suez fallback) within
  the 72-hour pre-departure window, and the revised ETA is pushed to the
  destination-port agent so customs pickup is scheduled within 24 hours of
  unloading.

## Project layout

```
main.go                      HTTP entry point, graceful shutdown
config.json                  runtime configuration
internal/domain              cargo, voyage, booking, temperature state machines
internal/store               file-backed persistence with rollback
internal/app                 application orchestration, concurrency, idempotency
internal/scheduler            periodic housekeeping (release, compliance, reassign)
internal/server              HTTP handlers (net/http enhanced mux)
```

## Running

Build and run locally:

```sh
go build -o coldchain .
./coldchain -config config.json
```

The service listens on **:49178** by default and persists state to
`data/state.json`.

## Docker

```sh
docker build -t coldchain .
docker run -p 49178:49178 coldchain
```

Multi-arch builds (amd64 + arm64):

```sh
docker buildx build --platform linux/amd64,linux/arm64 -t coldchain .
```

The final image is based on `alpine:3.20`, keeps only the runtime binary and
config, and `EXPOSE 49178`.

## Main HTTP interfaces

| Method | Path                              | Description                                  |
|--------|-----------------------------------|----------------------------------------------|
| POST   | `/voyages`                        | Create a voyage (route, departure, eta)     |
| GET    | `/voyages`                        | List voyages                                 |
| GET    | `/voyages/{id}`                   | Voyage detail                                |
| POST   | `/voyages/{id}/cabins`            | Add a cabin for a cargo type                 |
| POST   | `/voyages/{id}/slots`             | Add a slot to a cabin                        |
| POST   | `/voyages/{id}/delay`             | Report a delay (triggers reassignment)       |
| GET    | `/voyages/{id}/eta`               | ETA and customs pickup deadline             |
| POST   | `/bookings`                       | Lock a slot (create booking)                |
| GET    | `/bookings/{id}`                   | Booking detail                              |
| POST   | `/bookings/{id}/deposit`          | Pay the deposit (idempotent)                 |
| POST   | `/bookings/{id}/precool`          | Mark pre-cooling complete                    |
| POST   | `/bookings/{id}/tempcurve`        | Upload the full temperature curve           |
| POST   | `/waitlist`                       | Join the waitlist (deposit-ordered)         |
| POST   | `/temperature/samples`            | Submit a temperature sample                  |
| GET    | `/temperature/{slotId}/alerts`    | Temperature alerts for a slot                |
| GET    | `/health`                         | Health check                                 |

### Example: end-to-end flow

```sh
# 1. Create an Arctic voyage departing 2026-09-01.
curl -s -XPOST :49178/voyages -d '{
  "id":"V260901","route":"arctic",
  "departure_at":"2026-09-01T08:00:00Z","eta":"2026-09-20T08:00:00Z"}'

# 2. Add an energy-storage cabin and slot.
curl -s -XPOST :49178/voyages/V260901/cabins -d '{"cabin_id":"C-ES","cargo_type":"energy_storage"}'
curl -s -XPOST :49178/voyages/V260901/slots -d '{"slot_id":"S-1","cabin_id":"C-ES"}'

# 3. Lock the slot and pay the deposit.
curl -s -XPOST :49178/bookings -d '{"id":"B-1","voyage_id":"V260901","cargo_owner_id":"acme","cargo_type":"energy_storage"}'
curl -s -XPOST :49178/bookings/B-1/deposit

# 4. Submit temperature samples; a sustained deviation raises an alert.
curl -s -XPOST :49178/temperature/samples -d '{"slot_id":"S-1","timestamp":"2026-08-30T08:00:00Z","temp_c":-16,"set_temp_c":-20}'
```

## Testing

```sh
go fmt ./...
go test -timeout=120s -count=1 ./...
```

Tests cover normal paths, error paths, state transitions, concurrency
(concurrent slot locking, waitlist ordering), cancellation (scheduler
start/stop), and failure recovery (persistence reload, rollback). They run
fully offline with no external services.
