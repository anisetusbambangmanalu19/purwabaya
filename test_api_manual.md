# Manual API Test Commands for Purwabaya

Run these commands step by step to test the HTTP API.

---

## Setup

### Build and start server
```bash
make build
sudo ./purwabaya serve --counter-interval 5s
```

**Expected result:**
```
[purwabaya] counter collector started (interval=5s, output=/var/log/purwabaya/counters.json)
[purwabaya] purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

### Get session ID (required for all requests)
```bash
curl -X POST http://localhost:8080/api/v1/session
```

**Expected result:**
```json
{
  "session_id": "a1b2c3d4e5f6..."
}
```

### Set session variable (use your actual session_id)
```bash
export SID="<paste_session_id_here>"
```

---

## Test 1: Assign host-passthru

```bash
curl -X POST http://localhost:8080/api/v1/assign/host-passthru \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","local_ip":"10.10.0.2"}'
```

**Expected result:**
```json
{
  "id": ddmmyy001
}
```

---

## Test 2: Assign host-block

```bash
curl -X POST http://localhost:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.94","local_ip":"10.10.0.3"}'
```

**Expected result:**
```json
{
  "id": ddmmyy002
}
```

---

## Test 3: Assign port

```bash
curl -X POST http://localhost:8080/api/v1/assign/port \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.95","public_port":8080,"local_ip":"10.10.0.4","local_port":80,"proto":"tcp"}'
```

**Expected result:**
```json
{
  "id": ddmmyy003
}
```

---

## Test 4: List assigned IPs

```bash
curl -H "X-Session-Id: $SID" http://localhost:8080/api/v1/assigned
```

**Expected result:**
```json
[
  {
    "public_ip": "192.168.8.93",
    "mode": "host_passthru",
    "assignments": [...],
    "settings": {...}
  },
  {
    "public_ip": "192.168.8.94",
    "mode": "host_block",
    "assignments": [...],
    "settings": {...}
  },
  {
    "public_ip": "192.168.8.95",
    "mode": "port",
    "assignments": [...],
    "settings": {...}
  }
]
```

---

## Test 5: Whitelist (for host-block IP)

```bash
curl -X POST http://localhost:8080/api/v1/firewall/whitelist \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.94","source_ip":"192.168.8.1","port":22}'
```

**Expected result:**
```json
{
  "id": ddmmyy004
}
```

---

## Test 6: Blacklist

```bash
curl -X POST http://localhost:8080/api/v1/firewall/blacklist \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","source_ip":"10.0.0.100","port":0}'
```

**Expected result:**
```json
{
  "id": ddmmyy005
}
```

---

## Test 7: List firewall rules

```bash
curl -H "X-Session-Id: $SID" "http://localhost:8080/api/v1/firewall?public_ip=192.168.8.94"
```

**Expected result:**
```json
[
  {
    "id": ddmmyy004,
    "public_ip": "192.168.8.94",
    "source_ip": "192.168.8.1",
    "port": 22,
    "action": "whitelist",
    "auto_created": false,
    "created_at": "..."
  }
]
```

---

## Test 8: Set rate limit

```bash
curl -X POST http://localhost:8080/api/v1/rate-limit \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","rate":1000,"burst":500}'
```

**Expected result:**
```json
{
  "status": "ok"
}
```

---

## Test 9: Enable logging

```bash
curl -X POST http://localhost:8080/api/v1/logging \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","enabled":true}'
```

**Expected result:**
```json
{
  "status": "ok"
}
```

---

## Test 10: Verify settings applied

```bash
curl -H "X-Session-Id: $SID" http://localhost:8080/api/v1/assigned | python3 -m json.tool
```

**Expected result (check 192.168.8.93 settings):**
```json
{
  "public_ip": "192.168.8.93",
  "settings": {
    "public_ip": "192.168.8.93",
    "rate_limit_pps": 1000,
    "rate_burst": 500,
    "logging_on": true
  }
}
```

---

## Test 11: Deassign

```bash
# Deassign port assignment (ID ddmmyy003)
curl -X POST http://localhost:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"id":ddmmyy003}'
```

**Expected result:**
```json
{
  "status": "ok",
  "cascaded": true
}
```

---

## Test 12: Missing session ID (error case)

```bash
curl -X POST http://localhost:8080/api/v1/assign/host-passthru \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.99","local_ip":"10.10.0.99"}'
```

**Expected result:**
```json
{
  "error": "X-Session-Id header required",
  "code": "ERR_SESSION_REQUIRED"
}
```

---

## Test 13: Invalid IP (error case)

```bash
curl -X POST http://localhost:8080/api/v1/assign/host-passthru \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"invalid-ip","local_ip":"10.10.0.2"}'
```

**Expected result:**
```json
{
  "error": "invalid public IP: invalid-ip",
  "code": "ERR_INVALID_PARAM"
}
```

---

## Test 14: Not found (error case)

```bash
curl -X POST http://localhost:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"id":9999}'
```

**Expected result:**
```json
{
  "error": "assignment ID 9999 not found",
  "code": "ERR_NOT_FOUND"
}
```

---

## Cleanup

```bash
# Deassign all remaining IPs
curl -H "X-Session-Id: $SID" http://localhost:8080/api/v1/assigned
# Note the IDs and deassign each one

curl -X POST http://localhost:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"id":<ID>}'

# Stop server
sudo pkill purwabaya

# Clean counter file
sudo rm -f /var/log/purwabaya/counters.json
```

---

## Summary

| Test | Endpoint | Method | Pass Criteria |
|------|----------|--------|---------------|
| 1 | `/assign/host-passthru` | POST | Returns `{"id": N}` |
| 2 | `/assign/host-block` | POST | Returns `{"id": N}` |
| 3 | `/assign/port` | POST | Returns `{"id": N}` |
| 4 | `/assigned` | GET | Returns array of assignments |
| 5 | `/firewall/whitelist` | POST | Returns `{"id": N}` |
| 6 | `/firewall/blacklist` | POST | Returns `{"id": N}` |
| 7 | `/firewall?public_ip=X` | GET | Returns array of ACL entries |
| 8 | `/rate-limit` | POST | Returns `{"status": "ok"}` |
| 9 | `/logging` | POST | Returns `{"status": "ok"}` |
| 10 | `/assigned` | GET | Settings reflect rate-limit/logging |
| 11 | `/deassign` | POST | Returns `{"status": "ok", "cascaded": bool}` |
| 12 | Missing X-Session-Id | POST | Returns ERR_SESSION_REQUIRED |
| 13 | Invalid IP | POST | Returns ERR_INVALID_PARAM |
| 14 | ID not found | POST | Returns ERR_NOT_FOUND |
