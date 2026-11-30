# 鲲鹏性能指标监控插件 用户指南

本文档介绍鲲鹏性能指标监控插件（下文简称kunpeng-perf-monitor），说明环境准备、部署、配置、指标查询和故障处理方法，适用于需要在鲲鹏服务器Kubernetes集群上部署节点性能监控组件的用户。

## 简介<a name="devkit-collector-introduction"></a>

kunpeng-perf-monitor是一款面向鲲鹏服务器Kubernetes集群的节点性能监控组件，以DaemonSet方式部署在集群节点上，并通过Prometheus Exporter接口提供性能指标。

DevKit Collector是kunpeng-perf-monitor中基于[Kunpeng DevKit Tuner CLI](https://www.hikunpeng.com/document/detail/zh/kunpengdevps/profiler/profiler/KunpengDevKitCli_0032.html)实现的采集组件。该组件周期性采集CPU流水线、Cache和内存访问数据，并将采集结果转换为Prometheus指标，用于分析CPU流水线瓶颈、内存访问效率和带宽等性能问题。

通过部署DevKit Collector，用户可以在Prometheus或Grafana中持续观察节点性能变化，缩短性能瓶颈的定位时间。本文介绍DevKit Collector的环境准备、部署、配置、指标查询和故障处理方法。DevKit Collector包含以下两个采集器。

**表 1** DevKit Collector采集器说明<a id="devkit-collector采集器说明"></a>

|采集器|用途|支持的采集范围|
|--|--|--|
|devkit-topdown|分析CPU流水线瓶颈|system、CPU、PID|
|devkit-memory|采集Cache、内存等相关指标|system、CPU|

本文提供以下两种部署模式。

- 独立模式：用于首次部署和快速验证。部署清单创建ClusterIP Service并为插件启用HTTPS和Basic Auth，可使用端口转发查看当前指标。该模式不依赖kube-prometheus，不保存历史数据，也不能在Grafana中查看指标趋势。
- Prometheus模式：用于持续采集、存储和可视化指标。该模式要求集群已经部署kube-prometheus，并通过ServiceMonitor将DevKit Collector接入Prometheus；接入接入Prometheus后可使用Grafana进行指标可视化（kube-prometheus完整部署时会包含Grafana的部署，不需要单独操作）。

首次使用时建议先部署独立模式，确认DevKit Collector可以正常采集指标后，再根据需要切换到Prometheus模式。

>![](public_sys-resources/icon-note.gif) **说明：** 
>
> 独立模式和Prometheus模式使用相同名称的Kubernetes资源，两种模式不能同时部署。切换模式前需要先卸载当前模式。

## 环境要求<a name="devkit-collector-environment-requirements"></a>

本文基于特定环境提供指导。在正式操作前，请确保软硬件和操作权限均满足要求。

>![](public_sys-resources/icon-note.gif) **说明：** 
>
> Kubernetes是本文的基础前置环境，kube-prometheus是Prometheus模式的外部前置环境。前置环境的安装部署不属于本文的说明内容，但本文提供相关链接作为部署参考，完成部署后请按照本节要求检查环境状态。

**硬件要求<a name="devkit-collector-hardware-requirements"></a>**

如[**表 2** 硬件要求](#devkit-collector硬件要求)所示。

**表 2** 硬件要求<a id="devkit-collector硬件要求"></a>

|项目|要求|
|--|--|
|处理器|鲲鹏950处理器|

**操作系统和软件要求<a name="devkit-collector-software-requirements"></a>**

如[**表 3** 已验证的操作系统和软件版本](#devkit-collector已验证的软件版本)所示。表中版本为已验证版本，使用其他兼容版本时需要自行验证。

**表 3** 已验证的操作系统和软件版本<a id="devkit-collector已验证的软件版本"></a>

|软件|版本或要求|获取方式|备注|
|--|--|--|--|
|操作系统|openEuler 24.03 LTS SP3|[openEuler 24.03 LTS SP3下载页面](https://www.openeuler.org/zh/download/archive/detail/?version=openEuler%2024.03%20LTS%20SP3)||
|Kubernetes|1.28.14|可参考[sealos部署k8s集群](https://sealos.cn/docs/advanced/k8s/getting-started)进行快速部署。|DevKit Collector运行环境|
|containerd|1.7.13|使用sealos安装k8s v1.28.14时一同安装|Kubernetes容器运行时|
|Go|推荐1.25.0|[Go官方下载页面](https://go.dev/dl/)|若官方链接下载速度太慢可替换为其他可信的国内下载源|
|Docker|18.09.0|yum安装|用于构建kunpeng-perf-monitor镜像|
|kube-prometheus|release-0.16|参考[kube-prometheus release-0.16官方文档](https://github.com/prometheus-operator/kube-prometheus/tree/release-0.16)进行安装和部署|Prometheus模式的前置环境|

Docker只用于构建`kunpeng-perf-monitor`镜像，Kubernetes节点使用containerd作为底层的容器运行时。

部署前执行以下命令检查Kubernetes节点。

```bash
kubectl get nodes -L kubernetes.io/arch -o wide
```

目标节点应处于`Ready`状态，`kubernetes.io/arch`应为`arm64`。

当前用户还应具有创建DaemonSet、Service、ConfigMap、Secret、ServiceAccount、Role和RoleBinding等资源的权限。

## 编译镜像<a name="devkit-collector-build"></a>

编译前请确保编译镜像的服务器可以访问Go module、DevKit Tuner CLI下载地址，并能拉取容器基础镜像。

**编译前准备<a name="devkit-collector-build-preparation"></a>**

检查Go和Docker，确保其已安装并版本符合要求。

```bash
go version
docker version
```

Go版本推荐1.25，Docker daemon应处于可用状态。

**操作步骤<a name="devkit-collector-build-steps"></a>**

1. 获取源码。

    ```bash
    git clone https://gitcode.com/boostkit/cloud-native.git
    cd /path/to/cloud-native
    ```

    `/path/to/cloud-native`表示实际的源码目录，后续命令均在该目录中执行。

2. 构建`kunpeng-perf-monitor:1.0`镜像。

    ```bash
    make kunpeng-perf-monitor-docker
    ```

    构建过程会使用`Dockerfile.kunpeng-perf-monitor`编译容器镜像，并将Kunpeng DevKit Tuner CLI安装到镜像的`/opt/devkit`目录。

3. 查看镜像是否构建成功。

    ```bash
    docker images | grep kunpeng-perf-monitor
    ```

    能查询到`kunpeng-perf-monitor`且tag为`1.0`，说明镜像已经构建成功。

4. 检查镜像中的exporter和DevKit Tuner CLI。

    ```bash
    docker run --rm --entrypoint sh kunpeng-perf-monitor:1.0 -c \
      'test -x /bin/kunpeng-perf-monitor && \
       test -x /opt/devkit/devkit && \
       test -f /opt/devkit/execute.ini && \
       test -f /opt/devkit/tuner/lib/libkperf.so'
    ```

    命令退出码为`0`且没有错误输出，说明镜像包含DevKit Collector运行所需文件。

5. 将镜像导出为tar包。

    ```bash
    docker save kunpeng-perf-monitor:1.0 -o kunpeng-perf-monitor-1.0.tar
    ```

6. 将`kunpeng-perf-monitor-1.0.tar`复制到每个ARM64目标节点，然后导入Kubernetes。

    ```bash
    ctr -n k8s.io images import kunpeng-perf-monitor-1.0.tar
    ctr -n k8s.io images ls | grep kunpeng-perf-monitor
    ```

    能查询到`kunpeng-perf-monitor:1.0`，说明镜像已经导入成功。

>![](public_sys-resources/icon-notice.gif) **须知：** 
>
> 部署清单使用`imagePullPolicy: IfNotPresent`，可避免重复拉取镜像。如果导入镜像前环境内已有`kunpeng-perf-monitor:1.0`镜像，需要删除节点上的旧镜像或导入后确认镜像内容已经更新。

## 准备证书与认证配置<a name="devkit-collector-security-preparation"></a>

kunpeng-perf-monitor默认通过`/metrics`提供指标，支持通过`--web.listen-address`设置监听地址和端口，通过`--web.config.file`加载HTTPS和Basic Auth配置。

使用本文任一种部署清单前，都需要准备HTTPS证书和Basic Auth配置。在master节点准备一次并创建Secret后，Kubernetes会将Secret挂载到各节点的插件Pod，无需在每个节点重复创建证书。

以下准备步骤在master节点的同一个Bash终端中按顺序执行，需要`kubectl`、`openssl`和`htpasswd`。若缺少`openssl`或`htpasswd`，可在openEuler上使用root权限执行以下命令，下载并安装`openssl`和提供`htpasswd`的`httpd-tools`。

```bash
yum install -y openssl httpd-tools
```

检查所需命令是否可用，正常情况下会输出各命令的路径。

```bash
command -v kubectl openssl htpasswd
```

1. 准备证书文件。

    先创建证书和凭据的存储目录。以下示例使用当前账号的固定目录`$HOME/.config/kunpeng-perf-monitor/security`，通过`umask 077`和`chmod 700`限制其他账号访问。

    ```bash
    umask 077
    PERF_MONITOR_SECURITY_DIR="$HOME/.config/kunpeng-perf-monitor/security"
    mkdir -p "$PERF_MONITOR_SECURITY_DIR"
    chmod 700 "$PERF_MONITOR_SECURITY_DIR"
    printf 'Security files: %s\n' "$PERF_MONITOR_SECURITY_DIR"
    ```

    再生成有效期为365天的自签证书用于验证，并将自签证书复制为供客户端校验使用的`ca.crt`。已有匹配服务名称的有效`tls.crt`、`tls.key`和`ca.crt`时，可复用这些文件并跳过以下命令。建议生产环境使用受信任CA签发的证书。

    ```bash
    openssl req -x509 -newkey rsa:3072 -sha256 -nodes -days 365 \
      -keyout "$PERF_MONITOR_SECURITY_DIR/tls.key" \
      -out "$PERF_MONITOR_SECURITY_DIR/tls.crt" \
      -subj '/CN=kunpeng-perf-monitor-devkit.default.svc' \
      -addext 'subjectAltName=DNS:kunpeng-perf-monitor.default.svc,DNS:kunpeng-perf-monitor-devkit.default.svc' \
      -addext 'extendedKeyUsage=serverAuth'
    cp "$PERF_MONITOR_SECURITY_DIR/tls.crt" "$PERF_MONITOR_SECURITY_DIR/ca.crt"
    ```

    `tls.crt`是服务端证书，`tls.key`是私钥，`ca.crt`供客户端校验证书。证书包含服务名称`kunpeng-perf-monitor-devkit.default.svc`，与后续访问地址和ServiceMonitor配置一致。

2. 设置认证密码并生成服务端配置。

    先单独执行以下命令，按提示输入密码并回车。输入时终端不显示密码字符，建议使用强密码并妥善保存。

    ```bash
    read -r -s -p 'Prometheus scrape password: ' PERF_MONITOR_PASSWORD
    ```

    完成密码输入后，再执行以下命令，检查密码是否为空以及`htpasswd`是否成功生成完整格式的bcrypt哈希，校验通过后才写入凭据文件。如果提示密码为空或生成失败，必须检查依赖与输入，重新执行上一条输入命令及本代码块，完成后再继续。

    ```bash
    printf '\n'
    unset PERF_MONITOR_BCRYPT
    if [ -z "${PERF_MONITOR_PASSWORD:-}" ]; then
      printf 'Password must not be empty. Re-run the password input command.\n' >&2
    elif PERF_MONITOR_HTPASSWD="$(printf '%s\n' "$PERF_MONITOR_PASSWORD" | htpasswd -niBC 10 prometheus)" &&
         [[ "$PERF_MONITOR_HTPASSWD" =~ ^prometheus:\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$ ]]; then
      if printf '%s\n' "$PERF_MONITOR_HTPASSWD" > "$PERF_MONITOR_SECURITY_DIR/htpasswd" &&
         printf '%s' "$PERF_MONITOR_PASSWORD" > "$PERF_MONITOR_SECURITY_DIR/password" &&
         printf '%s' prometheus > "$PERF_MONITOR_SECURITY_DIR/username"; then
        PERF_MONITOR_BCRYPT="${PERF_MONITOR_HTPASSWD#prometheus:}"
      else
        printf 'Credential files could not be written. Check the security directory.\n' >&2
      fi
    else
      printf 'htpasswd generation failed. Check the password and httpd-tools installation.\n' >&2
    fi
    unset PERF_MONITOR_PASSWORD PERF_MONITOR_HTPASSWD
    ```

    再生成`web-config.yaml`，指定证书路径和认证用户。部署清单通过`--web.config.file`配置插件读取该文件。

    ```bash
    if [ -n "${PERF_MONITOR_BCRYPT:-}" ]; then
      cat > "$PERF_MONITOR_SECURITY_DIR/web-config.yaml" <<EOF_CONFIG
    tls_server_config:
      cert_file: /etc/kunpeng-perf-monitor/tls/tls.crt
      key_file: /etc/kunpeng-perf-monitor/tls/tls.key
    basic_auth_users:
      prometheus: "$PERF_MONITOR_BCRYPT"
    EOF_CONFIG
    else
      printf 'Credentials are not ready. Repeat the password preparation steps.\n' >&2
    fi
    unset PERF_MONITOR_BCRYPT
    ```

3. 创建证书Secret。

    `kunpeng-perf-monitor-tls`保存服务端证书和私钥，部署清单将其挂载到插件容器的`/etc/kunpeng-perf-monitor/tls`目录，用于提供HTTPS服务。

    ```bash
    kubectl -n default create secret tls kunpeng-perf-monitor-tls \
      --cert="$PERF_MONITOR_SECURITY_DIR/tls.crt" \
      --key="$PERF_MONITOR_SECURITY_DIR/tls.key" \
      --dry-run=client -o yaml | kubectl apply -f -
    ```

4. 创建认证配置Secret。

    `kunpeng-perf-monitor-web-config`保存`web-config.yaml`，部署清单将其挂载到`/etc/kunpeng-perf-monitor/web`目录，插件通过`--web.config.file`读取。`--dry-run=client -o yaml`生成Secret清单，`kubectl apply -f -`将其创建或更新到集群。

    ```bash
    kubectl -n default create secret generic kunpeng-perf-monitor-web-config \
      --from-file=web-config.yaml="$PERF_MONITOR_SECURITY_DIR/web-config.yaml" \
      --dry-run=client -o yaml | kubectl apply -f -
    ```

5. 仅Prometheus模式需要创建抓取凭据Secret，**独立模式跳过此步**。

    从独立模式切换到Prometheus模式前，必须补做此步，无需重新生成证书和密码。

    `kunpeng-perf-monitor-scrape`保存用户名、密码和CA证书，供Prometheus验证插件证书并通过认证。本文的ServiceMonitor引用该Secret，Prometheus Operator据此生成抓取配置，无需向Prometheus提供插件的私钥。该Secret必须与ServiceMonitor同处`default`命名空间。

    ```bash
    kubectl -n default create secret generic kunpeng-perf-monitor-scrape \
      --from-file=username="$PERF_MONITOR_SECURITY_DIR/username" \
      --from-file=password="$PERF_MONITOR_SECURITY_DIR/password" \
      --from-file=ca.crt="$PERF_MONITOR_SECURITY_DIR/ca.crt" \
      --dry-run=client -o yaml | kubectl apply -f -
    ```

建议保留master节点上的证书目录，供后续验证和备份使用，并妥善保存私钥和密码。

## 部署DevKit Collector<a name="devkit-collector-deployment"></a>

本节命令在已经获取源码并能访问Kubernetes集群的master节点上执行。首次使用时，建议先部署独立模式。

部署清单`config/kunpeng-perf-monitor/k8s/deployment-devkit.yaml`会在`default`命名空间创建以下资源。

**表 4** 默认部署资源<a id="devkit-collector默认部署资源"></a>

|资源|名称或值|
|--|--|
|ServiceAccount|kunpeng-perf-monitor|
|Role和RoleBinding|kunpeng-perf-monitor-config-reader|
|ConfigMap|kunpeng-perf-monitor-devkit-config|
|DaemonSet|kunpeng-perf-monitor-devkit|
|Service（ClusterIP）|kunpeng-perf-monitor-devkit|
|容器端口|9100|
|DevKit Tuner CLI|/opt/devkit/devkit|

> **须知：**
> Kunpeng DevKit Tuner CLI利用PMU抓取相关数据，因此部署文件将DaemonSet以root用户运行，并添加`SYS_ADMIN` capability，同时以只读方式挂载CPU和PMU相关sysfs。部署前应确认这些权限符合所在集群的安全策略。
> 此外DaemonSet设置了`hostPID: true`，用以获取节点上的进程信息。

**部署独立模式<a name="devkit-collector-standalone-deployment"></a>**

1. 进入源码目录。

    ```bash
    cd /path/to/cloud-native
    ```

2. 确认没有部署Prometheus模式。如果之前部署过Prometheus模式，先执行以下命令删除。

    ```bash
    kubectl delete -f config/kunpeng-perf-monitor/k8s/devkit-prometheus/deployment.yaml --ignore-not-found
    ```

3. 部署独立模式的DevKit Collector。

    ```bash
    kubectl apply -f config/kunpeng-perf-monitor/k8s/deployment-devkit.yaml
    ```

4. 等待DaemonSet就绪。

    ```bash
    kubectl rollout status \
      daemonset/kunpeng-perf-monitor-devkit --timeout=5m
    ```

    出现`daemon set "kunpeng-perf-monitor-devkit" successfully rolled out`，说明DaemonSet已经就绪。

5. 查看Pod和Service。

    ```bash
    kubectl get daemonset,pod,service -o wide
    ```

    每个符合条件的节点应运行一个`Running`且`Ready`的Pod。Service类型应为`ClusterIP`，端口应包含`9100/TCP`。类似如下输出：

    ```output
    NAME                                         DESIRED   CURRENT   READY   UP-TO-DATE   AVAILABLE   NODE SELECTOR              AGE   CONTAINERS             IMAGES                     SELECTOR
    daemonset.apps/kunpeng-perf-monitor-devkit   1         1         1       1            1           kubernetes.io/arch=arm64   43h   kunpeng-perf-monitor   kunpeng-perf-monitor:1.0   app.kubernetes.io/component=devkit-collector,app.kubernetes.io/name=kunpeng-perf-monitor

    NAME                                    READY   STATUS    RESTARTS   AGE   IP             NODE     NOMINATED NODE   READINESS GATES
    pod/kunpeng-perf-monitor-devkit-kflkq   1/1     Running   0          43h   100.64.0.149   master   <none>           <none>

    NAME                                  TYPE        CLUSTER-IP    EXTERNAL-IP   PORT(S)          AGE   SELECTOR
    service/kubernetes                    ClusterIP   10.96.0.1     <none>        443/TCP          21d   <none>
    service/kunpeng-perf-monitor-devkit   ClusterIP   10.96.1.186   <none>        9100/TCP   43h   app.kubernetes.io/component=devkit-collector,app.kubernetes.io/name=kunpeng-perf-monitor
    ```

**（可选）部署Prometheus模式<a name="devkit-collector-prometheus-deployment"></a>**

如果**集群已经按照[kube-prometheus release-0.16官方文档](https://github.com/prometheus-operator/kube-prometheus/tree/release-0.16)完成Prometheus的部署，并希望由Prometheus自动发现DevKit Collector、持续收集指标并通过Grafana进行可视化**，可以执行以下步骤。

1. 检查`ServiceMonitor` CRD、Prometheus Service和Grafana Service。

    ```bash
    kubectl api-resources | grep -w servicemonitors
    kubectl -n monitoring get service prometheus-k8s grafana
    ```

    应能查询到`ServiceMonitor`资源以及`prometheus-k8s`和`grafana`两个Service，此时才可进行Devkit Collector的部署。

2. 确认Prometheus抓取凭据Secret已创建。

    从独立模式切换时，先完成[准备证书与认证配置](#devkit-collector-security-preparation)第5步，再执行以下命令检查。该Secret应包含`username`、`password`和`ca.crt`三个数据项。

    ```bash
    kubectl -n default get secret kunpeng-perf-monitor-scrape
    ```

3. 删除独立模式并等待旧Pod删除完成。

    ```bash
    kubectl delete -f config/kunpeng-perf-monitor/k8s/deployment-devkit.yaml \
      --ignore-not-found
    kubectl -n default wait --for=delete pod \
      -l app.kubernetes.io/component=devkit-collector --timeout=5m
    ```

    如果此前未部署独立模式，第二条命令可能提示没有匹配资源，可以继续下一步。

4. 部署Prometheus模式的Devkit Collector。

    ```bash
    kubectl apply -f config/kunpeng-perf-monitor/k8s/devkit-prometheus/deployment.yaml
    kubectl -n default rollout status \
      daemonset/kunpeng-perf-monitor-devkit --timeout=5m
    ```

5. 检查插件的Service。

    ```bash
    kubectl -n default get service kunpeng-perf-monitor-devkit
    ```

    该Service位于`default`命名空间，类型应为`ClusterIP`，端口应包含`9100/TCP`。

6. 检查插件的ServiceMonitor。

    ```bash
    kubectl -n default get servicemonitor kunpeng-perf-monitor-devkit -o yaml
    ```

    该ServiceMonitor由插件的Prometheus模式部署清单创建，用于配置Prometheus发现和抓取插件指标。`scheme`应为`https`，路径应为`/metrics`。`basicAuth`和`tlsConfig`引用的`kunpeng-perf-monitor-scrape` Secret必须位于ServiceMonitor所在的`default`命名空间；证书校验使用`kunpeng-perf-monitor-devkit.default.svc`，建议保留CA和主机名校验。

## 使用DevKit Collector<a name="devkit-collector-usage"></a>

### 验证指标采集<a name="devkit-collector-first-verification"></a>

DevKit Collector启动后会立即开始首次采集。TopDown和Memory在同一个Pod中串行执行，建议在Pod就绪后等待约15秒，再检查指标。

**独立模式<a name="devkit-collector-standalone-verification"></a>**

建议使用以下本机端口转发方式验证指标。端口转发由master节点上的`kubectl`建立，需要当前账号具有相应的Kubernetes权限。

1. 在master节点建立仅本机可访问的端口转发，并保持该终端运行。

    ```bash
    kubectl -n default port-forward --address 127.0.0.1 \
      service/kunpeng-perf-monitor-devkit 19100:9100
    ```

    示例中的`19100`是`kubectl`在master节点上监听的本机端口，`9100`是Service转发到插件Pod的指标端口。如需更改本机端口，请同步修改本条命令和下一步`curl`命令中的`19100`。

    同一个Service可以对应多个节点上的插件Pod。这条命令会从中自动选择一个Pod并建立连接，因此下一步查看的是该Pod所在节点的指标。如需验证指定节点，可根据部署检查输出中的`NODE`列找到该节点的插件Pod，再将命令中的`service/kunpeng-perf-monitor-devkit`替换为`pod/<pod-name>`。

2. 在同一master节点使用同一账号打开另一个终端，先设置证书存储目录。如果使用自定义目录，此处需填写准备证书时的相同路径。

    ```bash
    PERF_MONITOR_SECURITY_DIR="$HOME/.config/kunpeng-perf-monitor/security"
    ```

    再单独执行以下命令访问指标，按`curl`提示输入此前设置的密码。

    ```bash
    curl --noproxy kunpeng-perf-monitor-devkit.default.svc \
      --resolve kunpeng-perf-monitor-devkit.default.svc:19100:127.0.0.1 \
      --cacert "$PERF_MONITOR_SECURITY_DIR/ca.crt" --user prometheus \
      https://kunpeng-perf-monitor-devkit.default.svc:19100/metrics | \
      grep -E kunpeng_node_devkit
    ```

    `--resolve`保留证书中的服务名称，同时将连接指向本机转发端口；`--cacert`指定用于校验服务端证书的CA证书。建议使用`--cacert`校验服务端证书，避免通过`-k`跳过校验。默认system采集范围下，回显中应包含以下指标。

    ```output
    kunpeng_node_devkit_topdown_collection_success{target="system",target_type="system"} 1
    kunpeng_node_devkit_memory_collection_success{period_milliseconds="1000",target="system",target_type="system"} 1
    ```

    `collection_success=1`表示最近一次DevKit Tuner CLI执行和结果解析成功，若采集失败则为`0`，不会输出其他相关指标。

**Prometheus模式<a name="devkit-collector-prometheus-verification"></a>**

kube-prometheus默认通过ClusterIP提供Prometheus和Grafana服务，在集群内访问。

如果需要从其他机器访问Prometheus或Grafana，建议根据实际环境自行配置相关访问限制。

1. 检查kube-prometheus部署的Prometheus和Grafana Service。

    ```bash
    kubectl -n monitoring get service prometheus-k8s grafana
    ```

    这两个Service位于`monitoring`命名空间，分别提供Prometheus和Grafana的访问入口，默认类型为`ClusterIP`。

2. 检查kunpeng-perf-monitor部署清单创建的ServiceMonitor。

    ```bash
    kubectl -n default get servicemonitor kunpeng-perf-monitor-devkit -o yaml
    ```

    该资源位于`default`命名空间，定义Prometheus抓取插件指标的方式。检查其中的`scheme`是否为`https`、路径是否为`/metrics`，以及`basicAuth`和`tlsConfig`是否引用`kunpeng-perf-monitor-scrape` Secret。该Secret必须与ServiceMonitor同处`default`命名空间。

3. 在集群内或已配置访问入口的环境中查询Prometheus target。

    以下命令查询Prometheus自身的HTTP API。kube-prometheus默认配置下，`<prometheus-address>`填写Prometheus Service的`CLUSTER-IP`，`<port>`填写其web端口（默认9090）。Prometheus抓取插件指标时使用的HTTPS地址见返回结果中的`scrapeUrl`。

    ```bash
    curl -fsS 'http://<prometheus-address>:<port>/api/v1/targets?state=active' | \
      jq '.data.activeTargets[] |
        select(.labels.job == "kunpeng-perf-monitor") |
        {scrapeUrl,health,lastError,labels}'
    ```

    应有类似如下结果：

    ```output
    {
      "scrapeUrl": "https://<pod-ip>:9100/metrics",
      "health": "up",
      "lastError": "",
      "labels": {
        "container": "kunpeng-perf-monitor",
        "endpoint": "metrics",
        "instance": "<pod-ip>:9100",
        "job": "kunpeng-perf-monitor",
        "namespace": "default",
        "pod": "kunpeng-perf-monitor-devkit-bcclv",
        "service": "kunpeng-perf-monitor-devkit"
      }
    }
    ```

    `health`应为`up`，`lastError`应为空。随后可以在Prometheus或Grafana中查询相关指标。

### 配置采集范围<a name="devkit-collector-configure-scope"></a>

采集配置保存在ConfigMap `default/kunpeng-perf-monitor-devkit-config`的`devkit-tuner.yaml`中。ConfigMap更新通过校验后会自动生效，不需要重启Pod。

默认配置如下。

```yaml
topdown:
  cpu: ""
  pid: ""
  duration: 3
memory:
  cpu: ""
  duration: 3
  period: 1000
```

**表 5** ConfigMap字段说明<a id="devkit-collector-configmap字段说明"></a>

|字段|作用|合法值|
|--|--|--|
|topdown.cpu|指定TopDown CPU采集范围；为空表示system|CPU编号、范围或逗号分隔集合，例如0、0-3、0,2-3|
|topdown.pid|指定TopDown PID采集范围；为空表示system|纯数字或逗号分隔的PID，例如12345、12345,12346|
|topdown.duration|TopDown采集时长，单位为秒|1到5的整数；省略时为3|
|memory.cpu|指定Memory CPU采集范围；为空表示system|CPU编号、范围或逗号分隔集合|
|memory.duration|Memory采集时长，单位为秒|1到5的整数；省略时为3|
|memory.period|Memory采样周期，单位为毫秒|100或1000；省略时通常为1000|

配置时需要遵守以下规则。

- `topdown.cpu`和`topdown.pid`不能同时填写。
- `topdown.pid`不接受`ALL`。
- Memory不支持PID或cgroup采集范围。
- `memory.duration`为`1`时，`memory.period`必须省略或设置为`100`。
- TopDown profile level固定为`-L 0`，Memory metric固定为`-m 1`，用户不能通过ConfigMap修改。
- 配置中包含未知字段、错误类型或非法值时，DevKit Collector会拒绝整份配置并继续使用上一份有效配置。

执行以下步骤修改采集范围。

1. 查看当前ConfigMap。

    ```bash
    kubectl -n default get configmap kunpeng-perf-monitor-devkit-config \
      -o jsonpath='{.data.devkit-tuner\.yaml}'
    ```

2. 创建完整的新配置。以下示例将TopDown和Memory都设置为CPU `0-3`采集范围。

    ```bash
    cat > /tmp/devkit-tuner.yaml <<'EOF'
    topdown:
      cpu: "0-3"
      pid: ""
      duration: 3
    memory:
      cpu: "0-3"
      duration: 3
      period: 1000
    EOF
    ```

3. 更新ConfigMap。

    ```bash
    kubectl -n default create configmap kunpeng-perf-monitor-devkit-config \
      --from-file=devkit-tuner.yaml=/tmp/devkit-tuner.yaml \
      --dry-run=client -o yaml | kubectl apply -f -
    ```

4. 查看DevKit Collector是否接受配置。

    ```bash
    kubectl -n default logs \
      -l app.kubernetes.io/component=devkit-collector --since=2m | \
      grep -E 'devkit_config_changed|devkit_config_rejected'
    ```

    出现`devkit_config_changed`表示配置已经生效。出现`devkit_config_rejected`表示配置被拒绝，DevKit Collector会继续使用上一份有效配置。

5. 等待下一轮采集（15-30s）后，再次查询相关指标。CPU `0-3`示例对应的标签应包含`target_type="cpu"`和`target="cpu0-3"`。

如需恢复system采集范围，请将`topdown.cpu`、`topdown.pid`和`memory.cpu`都设置为空字符串，再整体更新ConfigMap。**删除ConfigMap不会恢复默认值**，DevKit Collector会继续使用上一份有效配置。

如需删除ConfigMap，请执行：

```bash
kubectl -n default delete configmap kunpeng-perf-monitor-devkit-config
```

**TopDown PID采集范围示例<a name="devkit-collector-pid-scope-example"></a>**

```yaml
topdown:
  cpu: ""
  pid: "12345"
  duration: 3
```

该示例对应`target_type="pid"`和`target="pid12345"`。Memory配置保持原值，不能设置PID。

**（可选）调整后台采集周期<a name="devkit-collector-interval"></a>**

默认后台采集周期为`15`秒。环境变量`DEVKIT_COLLECT_INTERVAL`只接受正整数秒，例如`30`；不能填写`30s`、`5m`、小数、零或负数。非法值会记录`devkit_collect_interval_invalid`，并回退到`15`秒。

1. 临时修改当前DaemonSet的后台采集周期。

    ```bash
    kubectl -n default set env \
      daemonset/kunpeng-perf-monitor-devkit \
      DEVKIT_COLLECT_INTERVAL=30
    kubectl -n default rollout status \
      daemonset/kunpeng-perf-monitor-devkit --timeout=5m
    ```

2. 如需持久化配置，在实际使用的部署清单（如`config/kunpeng-perf-monitor/k8s/deployment-devkit.yaml`和`config/kunpeng-perf-monitor/k8s/devkit-prometheus/deployment.yaml`）中为容器增加以下环境变量，然后重新应用清单。

    ```yaml
    env:
    - name: DEVKIT_COLLECT_INTERVAL
      value: "30"
    ```

    根据当前部署模式，在源码根目录重新应用对应清单。

    ```bash
    # 独立模式
    kubectl apply -f config/kunpeng-perf-monitor/k8s/deployment-devkit.yaml

    # Prometheus模式
    kubectl apply -f config/kunpeng-perf-monitor/k8s/devkit-prometheus/deployment.yaml
    ```

    该变量只在进程启动时读取，修改后会触发Pod滚动更新。配置值小于`11`秒时不会阻止启动，但日志会出现`devkit_capacity_warning`。Prometheus模式下建议使该值与ServiceMonitor的`interval`保持一致。
3. 验证配置生效。
   使用如下命令查询当前采集周期：

   ```bash
   kubectl get daemonset/kunpeng-perf-monitor-devkit -o yaml | grep DEVKIT_COLLECT_INTERVAL -A 1
   ```

   预期输出：

   ```output
    - name: DEVKIT_COLLECT_INTERVAL
      value: "30"
   ```

### 查看指标<a name="devkit-collector-metrics"></a>

**表 6** TopDown主要指标<a id="devkit-collector-topdown指标"></a>

|指标|说明|
|--|--|
|kunpeng_node_devkit_topdown_cycles|最近采集窗口的CPU cycles|
|kunpeng_node_devkit_topdown_instructions|最近采集窗口的instructions|
|kunpeng_node_devkit_topdown_ipc_ratio|IPC比值|
|kunpeng_node_devkit_topdown_bound_percent|TopDown树节点百分比|
|kunpeng_node_devkit_topdown_pmu_event_count_value|PMU Event的窗口计数值|
|kunpeng_node_devkit_topdown_collection_success|最近一次TopDown采集是否成功|
|kunpeng_node_devkit_topdown_last_success_unixtime_seconds|最近一次TopDown成功采集时间|

**表 7** Memory主要指标<a id="devkit-collector-memory指标"></a>

|指标|说明|
|--|--|
|kunpeng_node_devkit_memory_cache_miss_percent|Cache Miss百分比|
|kunpeng_node_devkit_memory_ddr_system_bandwidth_megabytes_per_second|system DDR带宽|
|kunpeng_node_devkit_memory_access_bandwidth_megabytes_per_second|L1、L2、TLB Access带宽|
|kunpeng_node_devkit_memory_access_hit_percent|L1、L2、TLB命中率|
|kunpeng_node_devkit_memory_l3_read_bandwidth_megabytes_per_second|L3 read带宽|
|kunpeng_node_devkit_memory_l3_read_hit_bandwidth_megabytes_per_second|L3 read hit带宽|
|kunpeng_node_devkit_memory_l3_read_hit_percent|L3 read命中率|
|kunpeng_node_devkit_memory_ddrc_bandwidth_megabytes_per_second|DDRC read和write带宽|
|kunpeng_node_devkit_memory_collection_success|最近一次Memory采集是否成功|
|kunpeng_node_devkit_memory_last_success_unixtime_seconds|最近一次Memory成功采集时间|

带宽指标的单位为DevKit Tuner CLI报告中的MB/s。百分比和命中率指标为无量纲数值。所有业务指标都是最近采集窗口的Gauge快照，不应使用promql的`rate()`或`increase()`按Counter处理。

#### （可选）Prometheus查询示例promql

查询TopDown system采集范围的健康状态。

```promql
kunpeng_node_devkit_topdown_collection_success{
  job="kunpeng-perf-monitor",
  target_type="system",
  target="system"
}
```

查询Memory指标距离最近成功采集已经过去的秒数。

```promql
time() - kunpeng_node_devkit_memory_last_success_unixtime_seconds{
  job="kunpeng-perf-monitor"
}
```

查询TopDown中Memory Bound的子节点。

```promql
kunpeng_node_devkit_topdown_bound_percent{
  path=~"backend_bound\\.memory_bound\\..*"
}
```

>![](public_sys-resources/icon-note.gif) **说明：** 
>
> Prometheus的`up=1`只表示HTTP scrape成功。判断DevKit Collector后台采集是否成功时，应同时查询对应采集器的`collection_success`和`last_success_unixtime_seconds`。

#### （推荐）Grafana图形化查看指标<a name="devkit-collector-grafana"></a>

本节适用于**已经部署kube-prometheus**，并**使用Prometheus模式部署DevKit Collector**的场景。独立模式只提供`/metrics`接口，不会自动将历史数据写入Prometheus，因此不能直接在Grafana中查看趋势图。

**查看图形化指标**

1. 在浏览器中打开实际配置的Grafana访问地址。

2. 登录Grafana。默认用户名密码为`admin/admin`，登录后会要求修改密码，建议修改为复杂密码。
3. 查询相关指标。
   如下图所示，在左侧导航栏选择**Explore**，然后点击**Metric**，输入`devkit`便会自动列出所有相关指标，选择其中一个，最后点击**Run query**即可查看指标趋势图。

  ![Grafana操作图](figures/grafana-guide.png)

   能查询到`kunpeng_node_devkit_*`指标并显示随时间变化的曲线，说明本文的指标可视化流程已经完成。

>![](public_sys-resources/icon-note.gif) **说明：** 
>
> 在Explore页面右上角可设定查询时间范围。

### 故障处理<a name="devkit-collector-troubleshooting"></a>

1. 查看最近10分钟的DevKit Collector日志。

    ```bash
    kubectl -n default logs \
      -l app.kubernetes.io/component=devkit-collector \
      --timestamps --since=10m | \
      grep -E 'collection_(start|finish)|devkit_config_(rejected|deleted)|devkit_collect_interval_invalid|devkit_capacity_warning'
    ```

    正常采集会出现配对的`collection_start`和`collection_finish`，成功结束的日志包含`status=success`。

2. 根据现象排查问题。

    **表 8** 常见问题处理方法<a id="devkit-collector常见问题"></a>

    |现象|可能原因|处理方法|
    |--|--|--|
    |Pod启动失败并提示找不到镜像|镜像未导入containerd的k8s.io namespace，或节点仍使用旧镜像|执行ctr -n k8s.io images ls，重新导入镜像后删除失败Pod|
    |本机端口转发失败|Pod或Service未就绪，或缺少端口转发权限|检查Pod、Service、EndpointSlice和Kubernetes权限|
    |Pod提示Secret不存在|未完成安全配置准备|按证书与认证配置准备步骤在default命名空间创建Secret|
    |指标接口返回401|凭据缺失或密码不匹配|核对客户端密码与服务端bcrypt hash，建议保留认证|
    |Prometheus报证书错误|CA、证书SAN或serverName不匹配|核对客户端CA和服务身份，建议保留证书校验|
    |Prometheus抓取超时|ServiceMonitor、认证配置或可选网络策略不匹配|检查ServiceMonitor、Secret和实际启用的网络策略|
    |/metrics可访问但collection_success=0|DevKit Tuner CLI执行失败、超时或报告解析失败|查看collection_finish日志中的status和error|
    |ConfigMap修改不生效|配置校验失败，或ServiceAccount/RBAC不可用|检查devkit_config_rejected和ConfigMap监听日志，保留DevKit的必要令牌权限|
    |删除ConfigMap后没有恢复system采集范围|删除事件会保留上一份有效配置|重新提交CPU和PID均为空的完整配置|
    |Prometheus中没有target|ServiceMonitor未被Prometheus选中，或抓取凭据Secret缺失|检查Prometheus的serviceMonitorSelector、namespace selector、Service labels，以及default命名空间中的kunpeng-perf-monitor-scrape Secret|
    |Prometheus中up=1但业务采集失败|HTTP scrape正常，后台采集失败|查询两个采集器的collection_success和最近成功时间|

DevKit Tuner CLI或结果解析失败时，DevKit Collector会将本轮`collection_success`设置为`0`，并停止发布本轮业务指标，避免把旧数据误认为当前数据。最近一次成功采集时间会保留；问题修复后，下一轮成功采集会重新发布业务指标。

## （可选）卸载DevKit Collector<a name="devkit-collector-uninstall"></a>

根据当前部署模式选择对应命令。

1. 独立模式执行以下命令。

    ```bash
    kubectl delete -f config/kunpeng-perf-monitor/k8s/deployment-devkit.yaml \
      --ignore-not-found
    ```

2. Prometheus模式执行以下命令。

    ```bash
    kubectl delete -f config/kunpeng-perf-monitor/k8s/devkit-prometheus/deployment.yaml \
      --ignore-not-found
    ```

3. 检查资源是否已经删除。

    ```bash
    kubectl -n default get \
      daemonset,service,configmap,serviceaccount,role,rolebinding,servicemonitor \
      | grep kunpeng-perf-monitor || true
    ```

    没有回显结果，说明部署清单创建的DevKit Collector资源已经删除。

4. 确认插件已卸载且证书、凭据不再使用后，删除集群中的Secret。

    以下命令删除服务端证书、认证配置及Prometheus抓取凭据。独立模式未创建抓取凭据Secret时，`--ignore-not-found`会忽略该资源。

    ```bash
    kubectl -n default delete secret \
      kunpeng-perf-monitor-tls kunpeng-perf-monitor-web-config \
      kunpeng-perf-monitor-scrape --ignore-not-found
    ```

5. 在准备证书的master节点上使用原账号，删除本地证书和凭据文件。

    以下命令删除证书、私钥、认证配置和密码文件。如果使用自定义目录，请填写对应路径；需要留存时，建议先完成备份。

    ```bash
    PERF_MONITOR_SECURITY_DIR="$HOME/.config/kunpeng-perf-monitor/security"
    rm -f -- "$PERF_MONITOR_SECURITY_DIR/tls.crt" \
      "$PERF_MONITOR_SECURITY_DIR/tls.key" \
      "$PERF_MONITOR_SECURITY_DIR/ca.crt" \
      "$PERF_MONITOR_SECURITY_DIR/htpasswd" \
      "$PERF_MONITOR_SECURITY_DIR/password" \
      "$PERF_MONITOR_SECURITY_DIR/username" \
      "$PERF_MONITOR_SECURITY_DIR/web-config.yaml"
    ```

    文件清理完成后，删除空目录并清除当前终端中的目录变量。

    ```bash
    rmdir -- "$PERF_MONITOR_SECURITY_DIR"
    unset PERF_MONITOR_SECURITY_DIR
    ```

## 修订记录

   | 文档版本 | 发布日期   | 修改说明         |
   | -------- | ---------- | ---------------- |
   | 01       | 2026-09-30 | 第一次正式发布。 |
