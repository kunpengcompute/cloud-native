# KAE Device Plugin User Guide

<!-- md-trans-meta sourceCommit=cceb76ccfe151e0e5c52b00b46da46c66df4a9d3 translatedAt=2026-11-16T06:40:23.365Z pushedAt=2026-11-17T08:10:40.400Z nl=2 -->

This document describes how to deploy and use the KAE device plugin on a server running the openEuler OS, including plugin compilation and deployment, KAE device passthrough, and QoS settings. It is intended for users who need to pass through KAE devices to containers to accelerate encryption/decryption and data compression.

## Overview<a name="EN-US_TOPIC_0000002549772317"></a>

This document describes how to deploy and use the KAE device plugin on a server running the openEuler OS.

The Kunpeng Accelerator Engine (KAE) is a hardware-based acceleration solution built on Kunpeng processors. It supports encryption, decryption, and decompression. The KAE encryption and decryption module accelerates Secure Sockets Layer (SSL) and Transport Layer Security (TLS) applications. The KAE decompression modules accelerate data compression and decompression, greatly reducing processor consumption and improving efficiency.

This plugin automatically manages all KAE devices on the server and streamlines the KAE device passthrough operations. Using this plugin, you can pass through KAE devices to containers through simple statements to accelerate encryption, decryption, and data compression.

## Environment Requirements<a name="EN-US_TOPIC_0000002518412470"></a>

This document provides guidance based on specific environments. Before performing operations, ensure that your hardware and software meet the requirements.

**Hardware Requirements<a name="section8140133619490"></a>**

[**Table 1**](#hardware-requirement) lists the hardware requirement.

**Table 1** Hardware requirement<a id="hardware-requirement"></a>

|Item|Specification|
|--|--|
|CPU|Kunpeng 920 series processor or Kunpeng 950 processor|

**OS and Software Requirements<a name="section21631338357"></a>**

The OS and software versions in the table have been verified. For other versions, necessary adaptations are required before using this plugin. If Kubernetes or containerd is not installed in your environment, install it as described in [**Table 2**](#verified-os-and-software-versions).

**Table 2** Verified OS and software versions<a id="verified-os-and-software-versions"></a>

|Software|Version|How to Obtain|
|--|--|--|
|OS|openEuler 24.03 LTS SP2|[openEuler 24.03 LTS SP2 download page](https://www.openeuler.org/en/download/#openEuler%2024.03%20LTS%20SP2)|
|Kubernetes|1.25.16|See [Kubernetes Deployment Guide (CentOS & openEuler)](https://www.hikunpeng.com/document/detail/en/kunpengcpfs/ecosystemEnable/Kubernetes/kunpengk8s_04_0001.html).|
|containerd|1.7.10|See [Containerd Installation Guide (CentOS 8.1 and openEuler 20.03)](https://www.hikunpeng.com/document/detail/en/kunpengcpfs/ecosystemEnable/Containerd/kunpengcontainerd_03_0001.html).|
|Docker|18.0.9|Install it using Yum.|
|kae-device-plugin|1.0.0|[cloud-native code repository](https://gitcode.com/boostkit/cloud-native)|

## Plugin Compilation<a name="EN-US_TOPIC_0000002549892317"></a>

Before compiling the plugin, ensure that KAE devices are available and the KAE drivers have been installed in the cluster.

**Preparations<a name="section523822632720"></a>**

1. Ensure that the software and code described in [Table 2](#verified-os-and-software-versions) have been obtained.
2. Run the following commands to check whether KAE devices exist on the compute nodes:

    ```shell
    lspci | grep HPRE
    lspci | grep SEC
    lspci | grep ZIP
    ```

    - If KAE devices exist, an example command output is as follows:

        ![Command output showing KAE acceleration device entries after running lspci to filter HPRE, SEC, and ZIP](figures/en-us_image_0000002549892321.png)

    - If no command output is displayed, the license may not be installed on the current compute node. In this case, install the license as instructed in [Obtaining the License](https://www.hikunpeng.com/document/detail/en/kunpengaccel/kae/kae/docs/en/installation_guide.md#obtaining-the-license).

3. Run the following command to check whether the KAE drivers have been installed on the compute nodes:

    ```shell
    ls /sys/class/uacce
    ```

    An example command output is as follows. If no command output is displayed, the KAE drivers may not be installed. In this case, install the KAE drivers as instructed in [Installation Using the Source Code](https://www.hikunpeng.com/document/detail/en/kunpengaccel/kae/kae/docs/en/installation_guide.md#installation-using-the-source-code ).

    ![ls /sys/class/uacce command output listing the KAE drivers](figures/en-us_image_0000002518252552.png)

**Procedure<a name="section972652218309"></a>**

1. Obtain the plugin source code.

    ```shell
    git clone https://gitcode.com/boostkit/cloud-native.git
    ```

2. Compile the plugin code to obtain an image.

    ```shell
    cd /path/to/cloud-native
    make kae-device-plugin-docker
    ```

    >![](public_sys-resources/icon-note.gif) **NOTE:** 
    >Before compiling the plugin, ensure that Go 1.25 or later has been installed.

3. Check whether the image is compiled successfully.

    ```shell
    docker images | grep kae-device-plugin
    ```

    If the following information is displayed, the image is compiled successfully.

    ![Output of running docker images to filter kae-device-plugin, indicating that the image has been compiled successfully](figures/en-us_image_0000002518412474.png)

4. Export the compiled image as `kae-device-plugin.tar`.

    ```shell
    docker save kae-device-plugin:1.0 -o kae-device-plugin.tar
    ```

5. Copy the exported TAR package to the compute nodes and run the following command to import the image:
    - If the container runtime used by Kubernetes is containerd, run the following command to import the image:

        ```shell
        ctr -n k8s.io images import /path/to/kae-device-plugin.tar
        ```

    - If the container runtime used by Kubernetes is Docker, run the following command to import the image:

        ```shell
        docker load -i /path/to/kae-device-plugin.tar
        ```

## Plugin Deployment<a name="EN-US_TOPIC_0000002518252546"></a>

Before deploying the plugin, create KAE virtual functions (VFs) on the compute nodes and then deploy the plugin on the control node.

1. Run the following commands to create VFs:

    ```shell
    cd /path/to/cloud-native/Boostkit_CloudNative/K8S/deployments/kae-device-plugin
    python3 kae-init.py 4
    ```

    The following is an example of the command output. The command creates four VFs for each KAE device. You can set the number of VFs as required.

    ![Command output of running python3 kae-init.py 4 to create 4 VFs for each KAE device](figures/en-us_image_0000002549772323.png)

2. Run the following commands on the control node to deploy the KAE device plugin:

    ```shell
    cd /path/to/cloud-native/Boostkit_CloudNative/K8S/deployments/
    kubectl apply -k kae-device-plugin/overlay/qos
    ```

3. Check whether the plugin is successfully deployed.

    ```shell
    kubectl get pod -n kae-system
    ```

    An example command output is as follows:

    ![kubectl get pod -n kae-system output listing the running status of Pods in the kae-system namespace](figures/en-us_image_0000002518412472.png)

4. Check whether KAE devices have been managed.

    ```shell
    kubectl describe node <your compute node name>
    ```

    An example command output is as follows:

    ![kubectl describe node output showing the KAE device resource names in the allocatable resources of the node](figures/en-us_image_0000002549772321.png)

    If the KAE devices are available in the allocatable resources on the compute nodes, the devices have been successfully managed.

## Plugin Usage<a name="EN-US_TOPIC_0000002518412468"></a>

### KAE Device Passthrough<a id="KAE-device-passthrough"></a>

This section uses the HPRE device as an example to describe how to pass through a KAE device to a container.

To pass through other devices, change the resource name to that of the corresponding device as described in [**Table 1**](#mapping-between-kae-devices-and-their-resource-names).

**Table 1** Mapping between KAE devices and KAE device resource names<a id="mapping-between-kae-devices-and-their-resource-names"></a>

|KAE Device|Device Resource Name|
|--|--|
|HPRE|kae.kunpeng.com/hisi_hpre|
|SEC|kae.kunpeng.com/hisi_sec2|
|ZIP|kae.kunpeng.com/hisi_zip|

>![](public_sys-resources/icon-notice.gif) **NOTICE:** 
>KAE devices require KAE libraries for normal running. Generally, KAE libraries are not installed in containers. In this example, KAE libraries on the host are mapped to the container. In practice, you can install KAE libraries in the container or map the KAE libraries on the host to the container as required.

1. Make the declaration in the YAML file of the Pod.

    The device to be used is declared by adding `kae.kunpeng.com/hisi_hpre: "1"` to `requests` and `limits` in `resources`.

    ```yaml
    apiVersion: v1
    kind: Pod
    metadata:
      name: kae-test
    spec:
      containers:
      - name: kae-test
        image: kae-test:latest
        command: ["/bin/sh", "-c", "while true; do echo hello; sleep 300000; done"]
        imagePullPolicy: IfNotPresent
        resources:
          requests:
            kae.kunpeng.com/hisi_hpre: "1"
          limits:
            kae.kunpeng.com/hisi_hpre: "1"
        volumeMounts:
          - name: local-lib
            mountPath: /usr/local
      volumes:
        - name: local-lib
          hostPath:
            path: /usr/local/  
    ```

2. Deploy the Pod.

    ```shell
    kubectl apply -f kae-pod/kae-test-pod.yaml
    ```

3. After the deployment is complete, check the Pod status.

    ```shell
    kubectl get pod
    ```

    The command output is as follows. If the Pod status is `Running`, the installation is successful.

    ```output
    NAME       READY   STATUS    RESTARTS   AGE
    kae-test   1/1     Running   0          3h20m
    ```

4. Access the Pod and check whether the KAE device has been mounted.

    ```shell
    kubectl exec -it kae-test bash
    ls /dev
    ```

    `kae-test` indicates the Pod name. Change it to the Pod name you have defined.

5. If the `hisi_hpre-<x>` device exists in the `/dev` directory, the KAE device has been mounted successfully.

    ![ls /dev output listing device files such as hisi_hpre-x, indicating that the KAE device has been mounted](figures/en-us_image_0000002549892319.png)

### KAE Device QoS Setting<a id="kae-device-qos-setting"></a>

KAE devices support the quality of service (QoS) function. You can set QoS to allocate different bandwidths for KAE devices in different containers. Setting a higher KAE QoS for high-priority containers can ensure that the KAE devices in the containers have higher bandwidth, thereby guaranteeing the service quality.

1. Add the annotation `qos.kae.kunpeng.com/hisi_hpre: "500"` to the YAML file of the Pod to declare the QoS of the KAE devices. To set the QoS of other devices, see [KAE device QoS annotations](#kae-device-qos-annotations).

    ```yaml
    apiVersion: v1
    kind: Pod
    metadata:
      name: kae-test-qos
      annotations:
        qos.kae.kunpeng.com/hisi_hpre: "500"
    spec:
      containers:
      - name: kae-test-qos
        image: kae-test:latest
        command: ["/bin/sh", "-c", "while true; do echo hello; sleep 300000; done"]
        imagePullPolicy: IfNotPresent
        resources:
          requests:
            kae.kunpeng.com/hisi_hpre: "1"
          limits:
            kae.kunpeng.com/hisi_hpre: "1"
        volumeMounts:
          - name: local-lib
            mountPath: /usr/local
      volumes:
        - name: local-lib
          hostPath:
            path: /usr/local                                     
    ```

    **Table 1** KAE device QoS annotations<a id="kae-device-qos-annotations"></a>

   |KAE Device|Annotation Name|
   |--|--|
   |HPRE|qos.kae.kunpeng.com/hisi_hpre|
   |SEC|qos.kae.kunpeng.com/hisi_sec2|
   |ZIP|qos.kae.kunpeng.com/hisi_zip|

2. Deploy the Pod as instructed in [KAE Device Passthrough](#kae-device-passthrough).
3. Access the container and run the following command to check whether the QoS of the KAE devices is set successfully:

    ```shell
    kubectl exec -it kae-test-qos -- bash
    # Execute the command in the container.
    env
    ```

    An example command output is as follows. The PCI addresses of the KAE devices that are passed through to the container are displayed.

    ![env command output showing the KAE device PCI address](figures/en-us_image_0000002549772325.png)

    Based on the PCI addresses, **run the following command on the physical machine** to retrieve the file to check whether the QoS value is the same as that declared in the annotation:

    ```shell
    cat /sys/kernel/debug/hisi_hpre/0000:3a:00.0/alg_qos
    ```

    An example command output is as follows. The result is consistent with the value declared in the annotation `qos.kae.kunpeng.com/hisi_hpre: "500"`, indicating that the QoS setting is successful.

    ![Output showing that using cat to read alg_qos returns 500, which is consistent with the QoS value declared in the annotation](figures/en-us_image_0000002518252554.png)

## (Optional) Plugin Uninstallation<a name="EN-US_TOPIC_0000002549892315"></a>

Run the following command to uninstall the plugin:

```shell
kubectl delete -k kae-device-plugin/overlay/qos
```

## Change History

   | Version | Date   | Description         |
   | -------- | ---------- | ---------------- |
   | 01       | 2025-12-30 | This is the first official release.
