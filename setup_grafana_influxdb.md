# Setup InfluxDB + Grafana for Counter Visualization

Guide for Debian 11 (bullseye).

---

## Step 1: Download and Install InfluxDB 1.x

### Download
```bash
wget https://dl.influxdata.com/influxdb/releases/influxdb_1.8.10_amd64.deb
```

### Install
```bash
sudo dpkg -i influxdb_1.8.10_amd64.deb
```

### Start and enable service
```bash
sudo systemctl start influxdb
sudo systemctl enable influxdb
```

### Verify installation
```bash
influx -version
```

**Expected result:**
```
InfluxDB shell version: 1.8.10
```

---

## Step 2: Create InfluxDB Database

### Open InfluxDB shell
```bash
influx
```

### Create database
```sql
CREATE DATABASE purwabaya
```

### Verify database created
```sql
SHOW DATABASES
```

**Expected result:**
```
name: databases
name
----
_internal
purwabaya
```

### Exit shell
```sql
exit
```

---

## Step 3: Download and Install Grafana

### Download
```bash
wget https://dl.grafana.com/oss/release/grafana_10.0.3_amd64.deb
```

### Install
```bash
sudo dpkg -i grafana_10.0.3_amd64.deb
```

### Start and enable service
```bash
sudo systemctl start grafana-server
sudo systemctl enable grafana-server
```

### Verify installation
```bash
sudo systemctl status grafana-server
```

**Expected result:**
```
● grafana-server.service - Grafana instance
     Loaded: loaded (/lib/systemd/system/grafana-server.service; enabled; ...)
     Active: active (running) since ...
```

---

## Step 4: Start Purwabaya with InfluxDB

### Create an assignment (if not already)
```bash
sudo ./purwabaya assign-host-passthru --public-ip 192.168.8.93 --local-ip 10.10.0.2
```

### Start server with InfluxDB enabled
```bash
sudo ./purwabaya serve --counter-interval 5s --influxdb "http://localhost:8086/write?db=purwabaya"
```

**Expected result:**
```
[purwabaya] counter collector started (interval=5s, output=/var/log/purwabaya/counters.json)
[purwabaya] purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

### Verify data in InfluxDB
```bash
influx -database purwabaya -execute "SELECT * FROM ip_counters"
```

**Expected result:**
```
name: ip_counters
time                 bytes packets public_ip
----                 ----- ------- ---------
1690000000000000000  12345 678     192.168.8.93
```

---

## Step 5: Access Grafana Web UI

### Open browser
```
http://<your-server-ip>:3000
```

Example: `http://192.168.8.90:3000`

### Default login
| Field | Value |
|-------|-------|
| Username | admin |
| Password | admin |

You will be prompted to change the password on first login.

---

## Step 6: Add InfluxDB Data Source

1. Go to **Configuration** (gear icon) → **Data Sources**
2. Click **Add data source**
3. Select **InfluxDB**
4. Configure:

| Field | Value |
|-------|-------|
| Name | purwabaya-influxdb |
| URL | http://localhost:8086 |
| Database | purwabaya |
| HTTP Method | GET |

5. Click **Save & Test**

**Expected result:** "Data source is working"

---

## Step 7: Create Dashboard with Bar Gauge

### Create new dashboard
1. Click **+** (plus icon) → **Dashboard**
2. Click **Add visualization**
3. Select **purwabaya-influxdb** as data source

### Configure query
In the query editor, use raw query mode and paste:

**For bytes:**
```sql
SELECT last("bytes") FROM "ip_counters" GROUP BY "public_ip"
```

**For packets:**
```sql
SELECT last("packets") FROM "ip_counters" GROUP BY "public_ip"
```

### Select visualization
1. On the right panel, find **Visualization** dropdown
2. Select **Bar gauge**

### Configure bar gauge options
| Option | Recommended Value |
|--------|-------------------|
| Orientation | Horizontal |
| Display mode | LCD |
| Show unfilled area | On |

### Set title
- **Title** → "Traffic per IP (bytes)" or "Packets per IP"

### Save
1. Click **Apply**
2. Click **Save dashboard** (💾 icon)
3. Enter name: "Purwabaya Counters"
4. Click **Save**

---

## Step 8: Enable Auto-Refresh

1. Top right, click the **refresh dropdown** (🔄 arrow)
2. Select **5s** (matches counter-interval)
3. Save dashboard again with **Save current time range and refresh interval as default**

---

## Step 9: Add Second Panel (Optional)

To show both bytes and packets:

1. Click **Add** → **Visualization**
2. Query for packets:
   ```sql
   SELECT last("packets") FROM "ip_counters" GROUP BY "public_ip"
   ```
3. Set visualization to **Bar gauge**
4. Title: "Packets per IP"
5. Click **Apply**
6. Drag panels side by side
7. Save dashboard

---

## InfluxDB Data Structure

| Component | Value |
|-----------|-------|
| Measurement | `ip_counters` |
| Tag | `public_ip` (e.g., 192.168.8.93) |
| Field | `packets` (cumulative count) |
| Field | `bytes` (cumulative count) |
| Time | timestamp of collection |

### Useful InfluxDB Queries

```bash
# Show all measurements
influx -database purwabaya -execute "SHOW MEASUREMENTS"

# Show fields
influx -database purwabaya -execute "SHOW FIELD KEYS FROM ip_counters"

# Show tags
influx -database purwabaya -execute "SHOW TAG KEYS FROM ip_counters"

# Last 10 records
influx -database purwabaya -execute "SELECT * FROM ip_counters ORDER BY time DESC LIMIT 10"

# Data for specific IP
influx -database purwabaya -execute "SELECT * FROM ip_counters WHERE public_ip='192.168.8.93'"
```

---

## Troubleshooting

### Check InfluxDB is running
```bash
sudo systemctl status influxdb
curl -I http://localhost:8086/ping
```

**Expected:** `HTTP/1.1 204 No Content`

### Check Grafana is running
```bash
sudo systemctl status grafana-server
```

### Check data is being written
```bash
influx -database purwabaya -execute "SELECT * FROM ip_counters ORDER BY time DESC LIMIT 5"
```

### View purwabaya logs
```bash
# If running in foreground, logs appear in terminal
# Check JSONL file as backup
tail -f /var/log/purwabaya/counters.json
```

### Restart services
```bash
sudo systemctl restart influxdb
sudo systemctl restart grafana-server
```

---

## CLI Reference

```bash
# Start with InfluxDB + JSONL
sudo ./purwabaya serve --counter-interval 5s --influxdb "http://localhost:8086/write?db=purwabaya"

# Start with InfluxDB only (disable JSONL by not using default path - requires code change)
sudo ./purwabaya serve --counter-interval 5s --influxdb "http://localhost:8086/write?db=purwabaya"

# Start without counters
sudo ./purwabaya serve --no-counters

# Stop gracefully
Ctrl+C or: sudo pkill purwabaya
```

---

## Summary

| Service | Port | URL |
|---------|------|-----|
| InfluxDB | 8086 | http://localhost:8086 |
| Grafana | 3000 | http://localhost:3000 |
| Purwabaya API | 8080 | http://localhost:8080 |

| Database | Name |
|----------|------|
| InfluxDB | purwabaya |

| Grafana Dashboard | Visualization |
|-------------------|---------------|
| Purwabaya Counters | Bar gauge (bytes/packets per IP) |
