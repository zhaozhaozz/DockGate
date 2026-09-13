#!/usr/bin/env bash
set -u
cd "$(dirname "$0")/.."
mkdir -p temp/smoke && go build -o temp/dockgate ./cmd/dockgate || exit 1
PORT=${PORT:-$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')}
BASE=http://127.0.0.1:$PORT
ADMIN="Authorization: Bearer smoke-admin-token"
j() { python3 -c "
import sys,json
raw=sys.stdin.read()
try:
    d=json.loads(raw); print($1)
except Exception as e:
    print('RAW:', raw[:300].replace(chr(10),' '), '| ERR:', e)"; }

DOCKGATE_LISTEN=127.0.0.1:$PORT DOCKGATE_DATA_DIR=temp/smoke DOCKGATE_PUBLIC_URL=$BASE DOCKGATE_ADMIN_TOKEN=smoke-admin-token DOCKGATE_LOG_LEVEL=debug temp/dockgate > temp/smoke/server.log 2>&1 &
PID=$!
cleanup() { kill $PID 2>/dev/null; docker rm -f dockgate-smoke dockgate-smoke-solo >/dev/null 2>&1; docker compose -p dockgate-smoke-compose down >/dev/null 2>&1; docker volume rm dockgate-smoke-vol >/dev/null 2>&1; }
trap cleanup EXIT
for i in $(seq 1 30); do curl -sf $BASE/api/health >/dev/null && break; sleep 0.2; done
echo "health: $(curl -s $BASE/api/health)"

docker rm -f dockgate-smoke >/dev/null 2>&1
CID=$(docker run -d --name dockgate-smoke --label smoke=1 ubuntu:24.04 sh -c 'while true; do echo "tick $(date +%s)"; sleep 1; done')
echo "smoke container: $CID"

echo "--- admin list containers (count, has smoke)"
curl -s -H "$ADMIN" $BASE/api/admin/containers | j "(len(d), any(c['name']=='dockgate-smoke' for c in d))"
echo "--- admin unauthenticated -> $(curl -s -o /dev/null -w '%{http_code}' $BASE/api/admin/containers)"
echo "--- admin get container env_keys/mounts present"
curl -s -H "$ADMIN" $BASE/api/admin/containers/dockgate-smoke | j "(d['name'], d['state'], d['image'], 'env_keys' in d)"

echo "--- create agent"
AG=$(curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d '{"name":"Claude Code / MacBook","type":"claude-code"}' $BASE/api/admin/agents)
AGID=$(echo "$AG" | j "d['agent']['id']"); CRED=$(echo "$AG" | j "d['credential']")
echo "agent $AGID cred prefix ${CRED:0:12}"
AGENT="Authorization: Bearer $CRED"

echo "--- create grant (operate preset + explicit exec)"
GR=$(curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d "{\"agent_id\":\"$AGID\",\"resource_type\":\"container\",\"resource_id\":\"dockgate-smoke\",\"preset\":\"operate\",\"actions\":[\"container.read\",\"container.logs\",\"container.stats\",\"container.start\",\"container.stop\",\"container.restart\",\"container.exec\"],\"mode\":\"temporary\",\"duration_seconds\":3600}" $BASE/api/admin/grants)
echo "$GR" | j "d['sentence']"
GRID=$(echo "$GR" | j "d['grant']['id']"); INV=$(echo "$GR" | j "d['invite_url']")
echo "grant $GRID status $(echo "$GR" | j "d['grant']['status']")"

echo "--- agent before claim: resources empty, get denied"
curl -s -H "$AGENT" $BASE/api/agent/resources | j "len(d['containers'])"
echo "get before claim -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke)"

echo "--- claim invite"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -d "{\"invite\":\"$INV\"}" $BASE/api/agent/invites/claim | j "(d['grant']['status'], d['grant']['expires_at'] is not None, d['message'][:60])"
echo "claim again -> $(curl -s -H "$AGENT" -H 'Content-Type: application/json' -d "{\"invite\":\"$INV\"}" $BASE/api/agent/invites/claim)"

echo "--- agent resources / visibility"
curl -s -H "$AGENT" $BASE/api/agent/resources | j "[c['container']['name'] for c in d['containers']]"
curl -s -H "$AGENT" $BASE/api/agent/containers | j "[c['name'] for c in d]"
echo "other container (novnc-lan-gateway) -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/containers/novnc-lan-gateway) $(curl -s -H "$AGENT" $BASE/api/agent/containers/novnc-lan-gateway)"
echo "nonexistent container -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/containers/does-not-exist)"
echo "--- agent get (redacted: no env_keys, mounts without source)"
curl -s -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke | j "(d['name'], d['state'], 'env_keys' in d, d['labels'])"
echo "--- logs (tail 3)"
curl -s -H "$AGENT" "$BASE/api/agent/containers/dockgate-smoke/logs?tail=3"
echo "--- logs follow via SSE (2s)"
timeout 2 curl -s -N -H "$AGENT" "$BASE/api/agent/containers/dockgate-smoke/logs?tail=1&follow=1" | head -4
echo "--- stats"
curl -s -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke/stats | j "(d['cpu_percent'] >= 0, d['memory_usage'] > 0, d['pids'])"
echo "--- exec"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -d '{"cmd":["sh","-c","echo hello; echo err >&2; exit 3"]}' $BASE/api/agent/containers/dockgate-smoke/exec
echo; echo "--- exec timeout"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -d '{"cmd":["sleep","5"],"timeout_seconds":1}' $BASE/api/agent/containers/dockgate-smoke/exec | j "(d['timed_out'], d['exit_code'])"
echo "--- restart / stop / start"
curl -s -X POST -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke/restart | j "d['state']"
curl -s -X POST -H "$AGENT" -H 'Content-Type: application/json' -d '{"timeout":1}' $BASE/api/agent/containers/dockgate-smoke/stop | j "d['state']"
curl -s -X POST -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke/start | j "d['state']"
echo "--- remove denied (not granted) -> $(curl -s -o /dev/null -w '%{http_code}' -X DELETE -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke)"

echo "--- MCP tools/list"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' $BASE/mcp | j "(len(d['result']['tools']), [t['name'] for t in d['result']['tools']][:5])"
echo "--- MCP container_get"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"container_get","arguments":{"container":"dockgate-smoke"}}}' $BASE/mcp | j "(d['result'].get('isError'), d['result']['structuredContent']['name'], d['result']['structuredContent']['state'])"
echo "--- MCP container_logs"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"container_logs","arguments":{"container":"dockgate-smoke","tail":2}}}' $BASE/mcp | j "d['result']['content'][0]['text'][:80]"
echo "--- MCP denied other container"
curl -s -H "$AGENT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"container_logs","arguments":{"container":"novnc-lan-gateway"}}}' $BASE/mcp | j "(d['result'].get('isError'), d['result']['content'][0]['text'])"
echo "--- MCP unauthenticated -> $(curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' $BASE/mcp)"

echo "--- managed compose: save + up + get + logs + down"
python3 - <<PY > temp/smoke/compose.json
import json
y='services:\n  app:\n    image: ubuntu:24.04\n    command: sh -c "while true; do echo compose-tick; sleep 1; done"\n'
print(json.dumps({"name":"dockgate-smoke-compose","compose_yaml":y,"env_file":"FOO=bar\n"}))
PY
curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d @temp/smoke/compose.json $BASE/api/admin/compose | j "(d.get('name'), d.get('error'))"
curl -s -X POST -H "$ADMIN" $BASE/api/admin/compose/dockgate-smoke-compose/up | j "(d.get('exit_code'), d.get('error'), (d.get('output') or '')[-120:])"
curl -s -H "$ADMIN" $BASE/api/admin/compose/dockgate-smoke-compose | j "(d['managed'], d['status'], [s['name'] for s in d['services']])"
sleep 2; curl -s -H "$ADMIN" "$BASE/api/admin/compose/dockgate-smoke-compose/logs?tail=2"
echo "--- compose grant to agent (read+logs) then agent compose_get via container fallback"
GR2=$(curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d "{\"agent_id\":\"$AGID\",\"resource_type\":\"compose\",\"resource_id\":\"dockgate-smoke-compose\",\"preset\":\"readonly\",\"mode\":\"persistent\"}" $BASE/api/admin/grants)
INV2=$(echo "$GR2" | j "d['invite_url']")
curl -s -H "$AGENT" -H 'Content-Type: application/json' -d "{\"invite\":\"$INV2\"}" $BASE/api/agent/invites/claim | j "d['grant']['status']"
curl -s -H "$AGENT" $BASE/api/agent/compose/dockgate-smoke-compose | j "(d['status'], 'working_dir' in d)"
echo "--- agent compose view carries redacted container details"
curl -s -H "$AGENT" $BASE/api/agent/compose/dockgate-smoke-compose | j "(lambda c: (c['detail'] is not None, 'env_keys' in c['detail'], all(not m.get('source') for m in c['detail']['mounts']), len(c['detail']['networks'])))(d['services'][0]['containers'][0])"
echo "--- admin compose view has mount sources and env keys"
curl -s -H "$ADMIN" $BASE/api/admin/compose/dockgate-smoke-compose | j "(lambda c: ('env_keys' in c['detail'], c['detail']['restart_policy'], [n['name'] for n in c['detail']['networks']]))(d['services'][0]['containers'][0])"
curl -s -H "$AGENT" $BASE/api/agent/containers | j "[c['name'] for c in d]"
CC=$(docker ps -q -f label=com.docker.compose.project=dockgate-smoke-compose | head -1)
echo "agent logs of compose container via compose grant -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" "$BASE/api/agent/containers/$CC/logs?tail=1")"
echo "agent restart of compose container (not granted) -> $(curl -s -o /dev/null -w '%{http_code}' -X POST -H "$AGENT" $BASE/api/agent/containers/$CC/restart)"
curl -s -X POST -H "$ADMIN" $BASE/api/admin/compose/dockgate-smoke-compose/down | j "(d.get('exit_code'), d.get('error'))"

echo "--- image grant: pull denied for other repo, list filtered"
GR3=$(curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d "{\"agent_id\":\"$AGID\",\"resource_type\":\"image\",\"resource_id\":\"ubuntu\",\"preset\":\"operate\",\"mode\":\"persistent\"}" $BASE/api/admin/grants)
echo "$GR3" | j "(d['grant']['resource_key'], d['grant']['resource_label'])"
INV3=$(echo "$GR3" | j "d['invite_url']")
curl -s -H "$AGENT" -H 'Content-Type: application/json' -d "{\"invite\":\"$INV3\"}" $BASE/api/agent/invites/claim | j "d['grant']['status']"
curl -s -H "$AGENT" $BASE/api/agent/images | j "[i['repo_tags'] for i in d]"
curl -s -H "$AGENT" "$BASE/api/agent/images/inspect?ref=ubuntu:24.04" | j "(d['id'][:19], d['repositories'])"
echo "pull other repo -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" -H 'Content-Type: application/json' -d '{"ref":"nginx:latest"}' $BASE/api/agent/images/pull)"
echo "remove by id -> $(curl -s -H "$AGENT" -H 'Content-Type: application/json' -d "{\"ref\":\"$(docker images -q ubuntu:24.04)\"}" $BASE/api/agent/images/remove)"

echo "--- revoke first grant -> agent denied immediately"
curl -s -X POST -H "$ADMIN" $BASE/api/admin/grants/$GRID/revoke | j "d['status']"
echo "get after revoke -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/containers/dockgate-smoke)"
echo "--- disable agent -> 403"
curl -s -X PATCH -H "$ADMIN" -H 'Content-Type: application/json' -d '{"status":"disabled"}' $BASE/api/admin/agents/$AGID | j "d['status']"
echo "agent me after disable -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/me)"

echo "--- standalone container: admin create"
python3 - <<'PY' > temp/smoke/create.json
import json
print(json.dumps({"pull": False, "spec": {"name": "dockgate-smoke-solo", "image": "ubuntu:24.04", "command": ["sh","-c","while true; do echo solo $HELLO; sleep 1; done"], "env": ["HELLO=world"], "ports": [], "volumes": ["dockgate-smoke-vol:/data"], "restart_policy": "unless-stopped", "labels": {"smoke": "1"}, "privileged": False}}))
PY
curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d @temp/smoke/create.json $BASE/api/admin/containers | j "(d.get('name'), d.get('state'), d.get('restart_policy'), d.get('error'))"
SOLO=$(docker ps -q -f name=dockgate-smoke-solo | head -1); echo "solo id $SOLO"
echo "--- admin spec (env values visible, image defaults stripped)"
curl -s -H "$ADMIN" $BASE/api/admin/containers/dockgate-smoke-solo/spec | j "(d['env'], d['volumes'], d['restart_policy'], d['command'][:2])"
echo "--- re-enable agent, grant operate preset (includes container.recreate)"
curl -s -X PATCH -H "$ADMIN" -H 'Content-Type: application/json' -d '{"status":"active"}' $BASE/api/admin/agents/$AGID | j "d['status']"
GR4=$(curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d "{\"agent_id\":\"$AGID\",\"resource_type\":\"container\",\"resource_id\":\"dockgate-smoke-solo\",\"preset\":\"operate\",\"mode\":\"persistent\"}" $BASE/api/admin/grants)
echo "$GR4" | j "(d['grant']['resource_key'][:20], 'container.recreate' in d['grant']['actions'])"
INV4=$(echo "$GR4" | j "d['invite_url']")
curl -s -H "$AGENT" -H 'Content-Type: application/json' -d "{\"invite\":\"$INV4\"}" $BASE/api/agent/invites/claim | j "d['grant']['status']"
echo "--- agent recreate (pull=false) -> new id, grant migrated"
REC=$(curl -s -H "$AGENT" -H 'Content-Type: application/json' -d '{"pull":false}' $BASE/api/agent/containers/dockgate-smoke-solo/recreate)
echo "$REC" | j "(d['result']['old_id'][:12], d['result']['new_id'][:12], d['migrated_grants'], d['container']['state'], d.get('error'))"
NEWID=$(echo "$REC" | j "d['result']['new_id']")
echo "agent get by new id -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/containers/$NEWID)"
echo "agent get by old id -> $(curl -s -o /dev/null -w '%{http_code}' -H "$AGENT" $BASE/api/agent/containers/$SOLO)"
echo "old container gone -> $(docker ps -aq -f id=$SOLO | wc -l) (expect 0)"
echo "agent recreate with spec (must be refused) -> $(curl -s -H "$AGENT" -H 'Content-Type: application/json' -d '{"pull":false,"spec":{"name":"x","image":"ubuntu:24.04","env":[],"ports":[],"volumes":[],"restart_policy":"no","privileged":false}}' $BASE/api/agent/containers/dockgate-smoke-solo/recreate)"
echo "--- admin edit: change env + command, keep volume"
python3 - <<'PY' > temp/smoke/edit.json
import json
print(json.dumps({"pull": False, "spec": {"name": "dockgate-smoke-solo", "image": "ubuntu:24.04", "command": ["sh","-c","while true; do echo edited $HELLO; sleep 1; done"], "env": ["HELLO=again","EXTRA=1"], "ports": [{"host_port": 0, "container_port": 8080, "protocol": "tcp"}], "volumes": ["dockgate-smoke-vol:/data"], "restart_policy": "always", "privileged": False}}))
PY
curl -s -H "$ADMIN" -H 'Content-Type: application/json' -d @temp/smoke/edit.json $BASE/api/admin/containers/dockgate-smoke-solo/recreate | j "(d['result']['new_id'][:12], d['migrated_grants'], d['container']['restart_policy'], d.get('error'))"
sleep 2; curl -s -H "$ADMIN" "$BASE/api/admin/containers/dockgate-smoke-solo/logs?tail=1"
curl -s -H "$ADMIN" $BASE/api/admin/containers/dockgate-smoke-solo/spec | j "(sorted(d['env']), d['volumes'], d['restart_policy'])"
echo "volume survived -> $(docker volume ls -q -f name=dockgate-smoke-vol)"
echo "--- recreate of a compose container is refused"
curl -s -X POST -H "$ADMIN" -H 'Content-Type: application/json' -d "{\"name\":\"dockgate-smoke-compose\",\"compose_yaml\":\"services:\\n  app:\\n    image: ubuntu:24.04\\n    command: sleep 300\\n\"}" $BASE/api/admin/compose >/dev/null
curl -s -X POST -H "$ADMIN" $BASE/api/admin/compose/dockgate-smoke-compose/up >/dev/null
CC2=$(docker ps -q -f label=com.docker.compose.project=dockgate-smoke-compose | head -1)
echo "compose container recreate -> $(curl -s -o /dev/null -w '%{http_code}' -H "$ADMIN" -H 'Content-Type: application/json' -d '{"pull":false}' $BASE/api/admin/containers/$CC2/recreate)"
curl -s -X POST -H "$ADMIN" $BASE/api/admin/compose/dockgate-smoke-compose/down >/dev/null
echo "--- MCP container_recreate tool listed -> $(curl -s -H "$AGENT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":9,"method":"tools/list"}' $BASE/mcp | j "('container_recreate' in [t['name'] for t in d['result']['tools']], len(d['result']['tools']))")"
echo "--- dockai recreate"
export XDG_CONFIG_HOME=$PWD/temp/smoke/xdg; go build -o temp/dockai ./cmd/dockai && temp/dockai connect --server $BASE --credential "$CRED" >/dev/null && temp/dockai container recreate dockgate-smoke-solo | j "(d['result']['name'], d['migrated_grants'])"
docker rm -f dockgate-smoke-solo >/dev/null 2>&1; docker volume rm dockgate-smoke-vol >/dev/null 2>&1

echo "--- audit"
curl -s -H "$ADMIN" "$BASE/api/admin/audit?limit=200" | j "(d['total'], sorted(set((e['action'],e['result']) for e in d['entries'])))"
echo "--- agent list page"
curl -s -H "$ADMIN" $BASE/api/admin/agents | j "[(a['name'], a['status'], a['grant_count']) for a in d]"
echo "--- server errors in log:"; grep -iE 'level=(ERROR|WARN)' temp/smoke/server.log | grep -v 'admin token' | head -5
echo DONE
