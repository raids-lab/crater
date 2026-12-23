# Base image selection

Use the project or user-selected base when available. Recommend a new base when one is needed or when the user approves replacing an incompatible one.

- **Architecture** — If the node is known, check its CPU architecture with `crater node get <node> --json` or the Crater node page. `crater node gpu <node> --json` reports accelerator details. `crater resource ls --with-vendor-domain --json` lists resource names. Use the platforms actually supported by the application and its base.
- **NVIDIA** — Choose an official CUDA or framework image compatible with the target driver. Offer NVIDIA as a starting point if the workload requires an accelerator and the user has no vendor preference. [NVIDIA compatibility](https://docs.nvidia.com/deploy/cuda-compatibility/)
- **Ascend** — Match the card and driver to a CANN, PyTorch and `torch-npu` combination. Check 910B and 310P separately. Retain the base's accelerator packages and source its vendor setup where the workload, interactive shell or Python kernel needs it. In an available job, check `npu-smi info` and a tiny `torch_npu` operation as the job user. [Ascend PyTorch compatibility](https://github.com/Ascend/pytorch) · [vLLM Ascend images](https://quay.io/repository/ascend/vllm-ascend?tab=tags)
- **Iluvatar** — Choose the CoreX and framework image for the board and driver. Ask for the site's recommended image if the vendor guidance leaves the choice unresolved. [Iluvatar recipes](https://github.com/Deep-Spark/DeepSparkHub)
