#!/usr/bin/env bash
# shellcheck disable=SC2016 # stub bodies are single-quoted; they expand when the stub runs
# Offline tests for hack/*.sh. Each test_* function runs in a fresh
# temp dir ($T) with stub binaries in $T/bin first on PATH.
# Usage: bash hack/test.sh
set -uo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

fail() {
	echo "  $*" >&2
	return 1
}

# stub <name> <body>: write an executable stub script into $T/bin.
stub() {
	printf '#!/usr/bin/env bash\n%s\n' "$2" >"$T/bin/$1"
	chmod +x "$T/bin/$1"
}

# --- cluster.yaml, preflight.sh, wait.sh -----------------------------------

# curl stub: exit 0 if the URL (last arg) is listed in $T/urls, printing
# $T/index.html for a URL ending in /; else exit 22. Logs URLs to $T/curl.log.
curl_stub() {
	stub curl '
url="${!#}"
echo "$url" >>"$T/curl.log"
grep -qxF "$url" "$T/urls" 2>/dev/null || exit 22
[[ "$url" == */ ]] && cat "$T/index.html"
exit 0'
}

# pop <file>: print the first line and drop it, keeping the last line forever.
# kubectl stub: patch -> logged to $T/kubectl.log; get --raw -> exit code from
# $T/ready.seq; rollout -> exit code from $T/rollout.seq; jsonpath -> line from
# $T/status.seq; -o json -> $T/clusters.json.
kubectl_stub() {
	stub kubectl '
pop() { head -n1 "$1"; [[ $(wc -l <"$1") -gt 1 ]] && sed -i 1d "$1"; true; }
case "$*" in
*patch*) echo "$*" >>"$T/kubectl.log" ;;
*--raw*) exit "$(pop "$T/ready.seq")" ;;
*rollout*) exit "$(pop "$T/rollout.seq")" ;;
*jsonpath*) pop "$T/status.seq" ;;
*"-o json"*) cat "$T/clusters.json" ;;
esac'
}

preflight_env() {
	curl_stub
	kubectl_stub
	export IMAGE_URL=http://h/iso VERSION=v1.9.1 SEEDER_NAMESPACE=tink-system INVENTORY=hp-43 SEEDER_KUBECONFIG="$T/seeder"
	echo '{"items":[]}' >"$T/clusters.json"
}

test_cluster_template_renders() {
	local y
	y="$(RUN_ID=42 SEEDER_NAMESPACE=tink-system VERSION=v1.9.1 IMAGE_URL=http://h/iso VLAN_ID=2021 \
		INVENTORY=hp-43 ADDRESS_POOL=vlan2021-static-pool envsubst <"$DIR/cluster.yaml")" || fail "envsubst" || return
	yq -e '.metadata.name == "hvperf-42" and .metadata.namespace == "tink-system"
		and .metadata.labels["hvperf.harvesterhci.io/run-id"] == "42"
		and .spec.version == "v1.9.1" and .spec.imageURL == "http://h/iso"
		and .spec.nodes[0].inventoryReference.name == "hp-43"
		and .spec.nodes[0].addressPoolReference.name == "vlan2021-static-pool"
		and .spec.vipConfig.addressPoolReference.name == "vlan2021-static-pool"
		and .spec.clusterConfig.vlanID == 2021 and .spec.clusterConfig.wipeDisks == true
		and (.spec.clusterConfig.nameservers | join(",")) == "1.1.1.1,8.8.8.8"' <<<"$y" >/dev/null || fail "rendered: $y"
}

test_preflight_strips_trailing_slash() {
	preflight_env
	echo http://h/iso/v1.9.1/harvester-v1.9.1-amd64.iso >"$T/urls"
	local got
	got="$(IMAGE_URL=http://h/iso/ "$DIR/preflight.sh")" || fail "exit $?" || return
	[[ "$got" == "IMAGE_URL=http://h/iso" ]] || fail "stdout: $got" || return
	! grep -q '//v' "$T/curl.log" || fail "curl.log: $(cat "$T/curl.log")"
}

test_preflight_missing_iso_lists_dirs() {
	preflight_env
	echo http://h/iso/ >"$T/urls"
	echo '<a href="v1.9.1/">v1.9.1/</a> <a href="master/">master/</a> <a href="iso.sh">iso.sh</a>' >"$T/index.html"
	local err
	if err="$(VERSION=v9 "$DIR/preflight.sh" 2>&1 >/dev/null)"; then fail "want non-zero exit"; return; fi
	[[ "$err" == *"http://h/iso/v9/harvester-v9-amd64.iso"* && "$err" == *v1.9.1* && "$err" == *master* ]] || fail "stderr: $err"
}

test_preflight_inventory_in_use() {
	preflight_env
	echo http://h/iso/v1.9.1/harvester-v1.9.1-amd64.iso >"$T/urls"
	echo '{"items":[{"metadata":{"name":"hvperf-7"},"spec":{"nodes":[{"inventoryReference":{"name":"hp-43"}}]}}]}' >"$T/clusters.json"
	local err
	if err="$("$DIR/preflight.sh" 2>&1 >/dev/null)"; then fail "want non-zero exit"; return; fi
	[[ "$err" == *hvperf-7* ]] || fail "stderr: $err" || return
	echo '{"items":[{"metadata":{"name":"other"},"spec":{"nodes":[{"inventoryReference":{"name":"hp-74"}}]}}]}' >"$T/clusters.json"
	"$DIR/preflight.sh" >/dev/null || fail "hp-74 only: exit $?"
}

wait_env() {
	kubectl_stub
	bootstrap_fixture
	export SEEDER_NAMESPACE=tink-system SEEDER_KUBECONFIG="$T/seeder" TARGET_KUBECONFIG="$T/target"
}

test_wait_success() {
	wait_env
	printf 'tinkConfigReady\nclusterRunning\n' >"$T/status.seq"
	printf '1\n0\n' >"$T/rollout.seq"
	POLL_SECONDS=0 "$DIR/wait.sh" hvperf-42 >/dev/null 2>&1 || fail "exit $?" || return
	[[ -s "$T/target" ]] || fail "no target kubeconfig"
}

test_wait_retries_kubeconfig() {
	wait_env
	echo clusterRunning >"$T/status.seq"
	echo 0 >"$T/rollout.seq"
	touch "$T/curl.fail"
	(sleep 0.5 && rm "$T/curl.fail") &
	HARVESTER_TIMEOUT=5 POLL_SECONDS=0.2 timeout 10 "$DIR/wait.sh" hvperf-42 >/dev/null 2>&1 || fail "exit $?" || return
	[[ $(grep -c server-bootstrap "$T/curl.log") -gt 1 ]] || fail "no retry: $(cat "$T/curl.log")"
}

test_wait_install_timeout() {
	wait_env
	echo tinkConfigReady >"$T/status.seq"
	local rc=0
	INSTALL_TIMEOUT=1 POLL_SECONDS=0.2 timeout 5 "$DIR/wait.sh" hvperf-42 >/dev/null 2>&1 || rc=$?
	[[ $rc -ne 0 && $rc -ne 124 ]] || fail "exit $rc"
}

test_wait_harvester_timeout() {
	wait_env
	echo clusterRunning >"$T/status.seq"
	echo 1 >"$T/rollout.seq"
	local err rc=0
	err="$(HARVESTER_TIMEOUT=1 POLL_SECONDS=0.2 timeout 5 "$DIR/wait.sh" hvperf-42 2>&1 >/dev/null)" || rc=$?
	[[ $rc -ne 0 && $rc -ne 124 ]] || fail "exit $rc" || return
	[[ "$err" == *deploy/harvester* ]] || fail "stderr: $err"
}

# --- monitoring.sh ---------------------------------------------------------

monitoring_env() {
	kubectl_stub
	export TARGET_KUBECONFIG="$T/target" POLL_SECONDS=0 MONITORING_WARMUP=0
}

test_monitoring_enables_and_waits() {
	monitoring_env
	printf 'AddonEnabling\nAddonDeploySuccessful\n' >"$T/status.seq"
	printf '1\n0\n' >"$T/ready.seq"
	"$DIR/monitoring.sh" >/dev/null 2>&1 || fail "exit $?" || return
	grep -qF 'rancher-monitoring' "$T/kubectl.log" && grep -qF '"enabled":true' "$T/kubectl.log" ||
		fail "patch: $(cat "$T/kubectl.log" 2>/dev/null)" || return
	[[ ! -s "$T/ready.seq" || $(cat "$T/ready.seq") == 0 ]] || fail "Prometheus readiness not polled"
}

test_monitoring_timeout() {
	monitoring_env
	echo AddonEnabling >"$T/status.seq"
	echo 0 >"$T/ready.seq"
	local err rc=0
	err="$(MONITORING_TIMEOUT=1 POLL_SECONDS=0.2 timeout 5 "$DIR/monitoring.sh" 2>&1 >/dev/null)" || rc=$?
	[[ $rc -ne 0 && $rc -ne 124 ]] || fail "exit $rc" || return
	[[ "$err" == *AddonEnabling* ]] || fail "stderr: $err"
}

# --- kubeconfig.sh ---------------------------------------------------------

# bootstrap_fixture: throwaway CA in $T/ca.{crt,key}, a server-bootstrap
# response in $T/bootstrap.json, a Cluster in $T/clusters.json, and a curl stub
# that prints the response (exit 22 while $T/curl.fail exists).
bootstrap_fixture() {
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
		-subj /CN=test-ca -keyout "$T/ca.key" -out "$T/ca.crt" 2>/dev/null
	jq -n --arg ca "$(base64 -w0 "$T/ca.crt")" --arg key "$(base64 -w0 "$T/ca.key")" \
		'{ServerCA: {Content: $ca}, ClientCA: {Content: $ca}, ClientCAKey: {Content: $key}}' >"$T/bootstrap.json"
	echo '{"status":{"clusterAddress":"10.0.0.5","token":"tok"}}' >"$T/clusters.json"
	stub curl '
echo "$@" >>"$T/curl.log"
[[ -e "$T/curl.fail" ]] && exit 22
cat "$T/bootstrap.json"'
}

kubeconfig_env() {
	kubectl_stub
	bootstrap_fixture
	export SEEDER_NAMESPACE=tink-system SEEDER_KUBECONFIG="$T/seeder"
}

test_kubeconfig_ok() {
	kubeconfig_env
	"$DIR/kubeconfig.sh" hvperf-42 "$T/kc" || fail "exit $?" || return
	[[ $(stat -c %a "$T/kc") == 600 ]] || fail "mode $(stat -c %a "$T/kc")" || return
	yq -e '.clusters[0].cluster.server == "https://10.0.0.5:6443"' "$T/kc" >/dev/null || fail "kc: $(cat "$T/kc")" || return
	yq '.clusters[0].cluster."certificate-authority-data"' "$T/kc" | base64 -d | cmp -s - "$T/ca.crt" || fail "CA differs" || return
	yq '.users[0].user."client-certificate-data"' "$T/kc" | base64 -d >"$T/client.crt"
	openssl verify -CAfile "$T/ca.crt" "$T/client.crt" >/dev/null || fail "client cert not signed by ClientCA" || return
	local subj
	subj="$(openssl x509 -noout -subject -nameopt sep_multiline -in "$T/client.crt")"
	[[ "$subj" == *"O=system:masters"* && "$subj" == *"CN=admin"* ]] || fail "subject: $subj" || return
	openssl x509 -noout -checkend $((6 * 86400)) -in "$T/client.crt" >/dev/null || fail "expires within 6 days" || return
	! openssl x509 -noout -checkend $((8 * 86400)) -in "$T/client.crt" >/dev/null || fail "valid past 8 days" || return
	[[ -n $(yq '.users[0].user."client-key-data"' "$T/kc") ]] || fail "no client key" || return
	grep -qF 'server:tok' "$T/curl.log" || fail "curl.log: $(cat "$T/curl.log")" || return
	grep -qF 'https://10.0.0.5:9345/v1-rke2/server-bootstrap' "$T/curl.log" || fail "curl.log: $(cat "$T/curl.log")"
}

test_kubeconfig_missing_status() {
	kubeconfig_env
	echo '{"status":{"clusterAddress":"10.0.0.5","token":""}}' >"$T/clusters.json"
	local err
	if err="$("$DIR/kubeconfig.sh" hvperf-42 "$T/kc" 2>&1)"; then fail "want non-zero exit"; return; fi
	[[ "$err" == *token* ]] || fail "stderr: $err" || return
	[[ ! -e "$T/kc" ]] || fail "out-file written"
}

test_kubeconfig_bootstrap_fails() {
	kubeconfig_env
	touch "$T/curl.fail"
	local err
	if err="$("$DIR/kubeconfig.sh" hvperf-42 "$T/kc" 2>&1)"; then fail "want non-zero exit"; return; fi
	[[ ! -e "$T/kc" && ! -e "$T/kc.tmp" ]] || fail "out-file written" || return
	[[ "$err" != *tok* ]] || fail "token leaked: $err"
}

main() {
	local failed=0 t
	for t in $(declare -F | awk '{print $3}' | grep '^test_'); do
		T="$(mktemp -d)"
		export T
		mkdir -p "$T/bin"
		if (PATH="$T/bin:$PATH" "$t"); then
			echo "PASS $t"
		else
			echo "FAIL $t"
			failed=1
		fi
		rm -rf "$T"
	done
	return "$failed"
}

main
