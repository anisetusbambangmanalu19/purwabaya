# Startup Guide

Quick reference to start all services after server reboot.

---

## 1. Start InfluxDB

```bash
sudo systemctl start influxdb
```

Verify:
```bash
sudo systemctl status influxdb
```

---

## 2. Start Grafana

```bash
sudo systemctl start grafana-server
```

Verify:
```bash
sudo systemctl status grafana-server
```

---

## 3. Add IP aliases (if needed)

```bash
sudo ip addr add 192.168.8.93/24 dev ens2
sudo ip addr add 192.168.8.94/24 dev ens2
```

Verify:
```bash
ip a show ens2 | grep 192.168.8.9
```

---

## 4. Start Purwabaya

```bash
cd /home/equnix/equnix/nftools
sudo ./purwabaya serve --counter-interval 5s --influxdb "http://localhost:8086/write?db=purwabaya"
```

Or run in background:
```bash
sudo ./purwabaya serve --counter-interval 5s --influxdb "http://localhost:8086/write?db=purwabaya" &
```

---

## 5. Create assignments (if needed)

```bash
sudo ./purwabaya assign-host-passthru --public-ip 192.168.8.93 --local-ip 10.10.0.2
sudo ./purwabaya assign-host-passthru --public-ip 192.168.8.94 --local-ip 10.10.0.3
```

---

## Quick Status Check

```bash
# All services
sudo systemctl status influxdb --no-pager
sudo systemctl status grafana-server --no-pager
ps aux | grep purwabaya

# Ports
ss -tlnp | grep -E "8086|3000|8080"
```

**Expected ports:**
| Service | Port |
|---------|------|
| InfluxDB | 8086 |
| Grafana | 3000 |
| Purwabaya | 8080 |

---

## Quick Start All (copy-paste)

```bash
# Start services
sudo systemctl start influxdb
sudo systemctl start grafana-server

# Add IPs
sudo ip addr add 192.168.8.93/24 dev ens2 2>/dev/null
sudo ip addr add 192.168.8.94/24 dev ens2 2>/dev/null

# Start purwabaya
cd /home/equnix/equnix/nftools
sudo ./purwabaya serve --counter-interval 5s --influxdb "http://localhost:8086/write?db=purwabaya" &

# Create assignments
sleep 1
sudo ./purwabaya assign-host-passthru --public-ip 192.168.8.93 --local-ip 10.10.0.2
sudo ./purwabaya assign-host-passthru --public-ip 192.168.8.94 --local-ip 10.10.0.3
```

---

## Access URLs

| Service | URL |
|---------|-----|
| Grafana | http://192.168.8.90:3000 |
| Purwabaya API | http://192.168.8.90:8080 |
| InfluxDB | http://192.168.8.90:8086 |
