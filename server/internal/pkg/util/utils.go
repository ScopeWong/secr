package util

import (
	"net"
	"os"
	"strings"
)

// ResolveLocalIP 解析出当前服务的IP。
//
// 规则（优先级从高到低）：
//  1. 若识别到运行在容器内（Docker / Kubernetes），优先读取环境变量 HOST_IP
//     —— 这是 K8s downward API 注入宿主机内网 IP 的惯例
//     （`fieldRef: status.hostIP`），便于运维直接连到承载该 Pod 的物理/虚拟机；
//  2. 容器内但没有 HOST_IP，回退到容器内网卡 IP（仍可用于集群内通信）；
//  3. 非容器环境，直接探测本机首个非回环 IPv4。
//
// 抽出独立函数便于单测与他处复用。
func ResolveLocalIP() string {
	if isContainerEnv() {
		if hostIP := strings.TrimSpace(os.Getenv("HOST_IP")); hostIP != "" {
			return hostIP
		}
	}
	return detectIP()
}

// isContainerEnv 判断当前进程是否运行在 Docker / Kubernetes 容器内。
//
// 判定依据（任一命中即视为容器环境）：
//   - 环境变量 KUBERNETES_SERVICE_HOST 存在（K8s 注入到每个 Pod）；
//   - /.dockerenv 文件存在（Docker 默认会创建）；
//   - /run/.containerenv 文件存在（Podman / 部分 OCI 运行时）；
//   - /proc/1/cgroup 内容包含 docker / kubepods / containerd / cri-o 等关键字。
//
// 这里只做"启发式"判断，足够覆盖绝大多数生产场景；不必追求 100% 精确，
// 因为最终回退到 detectIP() 也是合法的 IP。
func isContainerEnv() bool {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	if data, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(data)
		for _, kw := range []string{"docker", "kubepods", "containerd", "cri-o", "/lxc/"} {
			if strings.Contains(s, kw) {
				return true
			}
		}
	}
	return false
}

// detectIP 探测本机首个非回环 IPv4
func detectIP() string {
	ifs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range ifs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		if v4 := ipnet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return "127.0.0.1"
}
