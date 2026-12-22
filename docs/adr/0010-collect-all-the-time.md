# ADR 0010: Collect all the time; the schedule gates the wake-ups

Status: accepted (owner decision on visum#772)

## Context

Outside the working window, nothing was collected except the notes chat, and health checks were off too: the data waited for the morning, a long night or weekend could lose mail beyond the page cap (#763), and urgent off-hours messages waited. visum#772 asked whether collection should run around the clock.

## Decision

**Visum collects all the time, day and night.** What the working window gates is only when the agent is woken — and that gate is decided by the owner and their agent (configurable), not fixed by Visum. Health is checked continuously; only the wake-ups it produces follow the schedule.

## Consequences

- No collection plan may drop a space or an account because the working window is closed; the window moves the wake-ups, not the collection.
- The nightly page-cap loss (#763) is prevented by collecting through the night, not by widening the window.
