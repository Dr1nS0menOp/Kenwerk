-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build reads the whole table and waits for the transactions running when it
-- starts, which on a long log of deliveries takes longer than the minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- Delivery reads the due deliveries of each endpoint in turn, the longest waiting first (wave
-- FX19). Only waiting deliveries are in this index, so it stays small however long the log is.
-- Built alongside, so deliveries are written while it builds. The previous release reads nothing
-- of it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS webhook_deliveries_endpoint_due_idx
    ON webhook_deliveries (endpoint_id, next_attempt) WHERE state = 'waiting';
