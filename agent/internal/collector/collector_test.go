package collector

import (
	"net"
	"testing"
)

// TestResolveReportIP_HostIPEnv 模拟"容器内 + 注入了 HOST_IP"场景：
// 通过 KUBERNETES_SERVICE_HOST 触发容器判定，HOST_IP 应被优先返回。
func TestResolveReportIP_HostIPEnv(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("HOST_IP", "192.168.10.20")

	got := ResolveReportIP()
	if got != "192.168.10.20" {
		t.Fatalf("expect HOST_IP=192.168.10.20, got %q", got)
	}
}

// TestResolveReportIP_ContainerWithoutHostIP 模拟"容器内 + 无 HOST_IP"场景：
// 应回退到容器内网卡 IP（即 detectIP 的结果），结果非空且与 detectIP 一致。
func TestResolveReportIP_ContainerWithoutHostIP(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	// 显式置空 HOST_IP（防止外部环境污染）
	t.Setenv("HOST_IP", "")

	got := ResolveReportIP()
	want := detectIP()
	if got != want {
		t.Fatalf("expect fallback to detectIP=%q, got %q", want, got)
	}
}

// TestResolveReportIP_NonContainer 模拟非容器环境：
// 不应受 HOST_IP 影响，必须直接走 detectIP。
//
// 这里通过 t.Setenv 把 KUBERNETES_SERVICE_HOST 置空来确保不会被外部 K8s 环境干扰；
// /.dockerenv、/proc/1/cgroup 在测试机上一般不存在或不含容器关键字，足以让
// isContainerEnv 返回 false。如果测试机本身就是容器，此用例会被跳过。
func TestResolveReportIP_NonContainer(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if isContainerEnv() {
		t.Skip("running inside a container, skip non-container case")
	}
	t.Setenv("HOST_IP", "1.2.3.4") // 非容器环境下应被忽略

	got := ResolveReportIP()
	if got == "1.2.3.4" {
		t.Fatalf("HOST_IP must be ignored outside container, got %q", got)
	}
	// 至少应能返回一个合法 IPv4（detectIP 在无网卡时回退 127.0.0.1）
	if net.ParseIP(got) == nil {
		t.Fatalf("expect a valid IPv4, got %q", got)
	}
}
