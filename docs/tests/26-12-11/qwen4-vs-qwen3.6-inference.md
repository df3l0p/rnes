# Qwen4-35B-A3B vs Qwen3.6-35B-A3B on llama.cpp

Inference-only comparison of the model `rnes` currently defaults to against
[`unsloth/Qwen4-35B-A3B-GGUF`](https://huggingface.co/unsloth/Qwen4-35B-A3B-GGUF)
on the same machine and llama.cpp build. No agentic coding run was done in
this round, so these numbers measure speed, memory and API compatibility, not
model quality or token efficiency.

**Bottom line:** Qwen4 loads and serves correctly, including tool calls, and
is dramatically better at long prompts. But at UD-Q4_K_M it is 59% larger and
about 20–32% slower on short prompts, and its native 1M context does not fit
in 64 GB through rnes's default router. Keep Qwen3.6 as the default until a
quality benchmark justifies the cost. If Qwen4 is used, cap the context with
`LLAMA_ARG_CTX_SIZE` (see below).

## Environment

| | |
|---|---|
| Date | 2026-12-10/11 |
| Machine | Apple M4 Max, 16 cores, 64 GB unified memory, macOS 27.2.1 |
| llama.cpp | 1.1.1, build 12977 (`1579b0254`), Homebrew, Metal + BLAS, 12 threads |
| Default model | `unsloth/Qwen3.6-35B-A3B-GGUF:Q4_K_M` (34.66 B params, 20.60 GiB) |
| Compared model | `unsloth/Qwen4-35B-A3B-GGUF:UD-Q4_K_M` (56.38 B params incl. 20 B n-gram embedding, 32.76 GiB) |
| Benchmark | `llama-bench -p 512,4096,16384 -n 128 -r 3 -o md` |
| API check | `llama-server -c 8192 -ngl 99 --jinja`, thinking disabled, one chat and one tool call |

Homebrew's 1.1.1 predates the latest Qwen4 kernels (b13146 is newer), but its
`libllama` already contains `qwen4exp`, and it loaded and ran the model
without errors.

Model cache: `~/.cache/huggingface/hub/models--unsloth--Qwen4-35B-A3B-GGUF/`
(34 GB: two UD-Q4_K_M shards, 23.66 GB + 11.52 GB, plus the 0.9 GB BF16
mmproj that `llama download` fetches automatically).

## Throughput

First run of each model, before the machine built up memory pressure. Peak
RSS is from `/usr/bin/time -l` around the whole `llama-bench` process.

| Test | Qwen3.6 Q4_K_M | Qwen4 UD-Q4_K_M | Delta |
|---|---:|---:|---:|
| pp512 (t/s) | 1598.06 ± 41.36 | 1090.76 ± 20.67 | **−31.7%** |
| pp4096 (t/s) | 1337.38 ± 66.81 | 986.21 ± 23.92 | **−26.3%** |
| pp16384 (t/s) | 944.12 ± 7.46 | 890.85 ± 11.28 | **−5.6%** |
| tg128 (t/s) | 86.68 ± 1.45 | 68.67 ± 1.95 | **−20.8%** |
| Peak RSS | 22.28 GB | 34.14 GB | **+53.2%** |
| Model file | 20.60 GiB | 32.76 GiB | +59.0% |

The shape matters more than the averages: from 512 to 16k prompt tokens,
Qwen3.6 loses 41% of its prompt-processing throughput, while Qwen4 loses only
18%. At 16k tokens the two are within 6% of each other. Qwen4's hybrid
linear/sparse attention is doing what the model card claims; it is just
paying a fixed cost for the much larger weight set on short prompts.

## Repeat run under memory pressure

The second run of each model, after several 20–35 GB loads, with other desktop
apps open. `sysctl vm.swapusage` reported 10.1 GB of 11.3 GB swap used and
about 1.1 GB free RAM during this phase.

| Test | Qwen3.6 Q4_K_M | Qwen4 UD-Q4_K_M | Delta |
|---|---:|---:|---:|
| pp512 (t/s) | 1613.87 ± 13.20 | 1097.33 ± 8.99 | −32.0% |
| pp4096 (t/s) | 1111.84 ± 39.04 | 854.11 ± 18.50 | −23.2% |
| pp16384 (t/s) | 944.95 ± 16.52 | 610.73 ± 71.34 | −35.4% |
| tg128 (t/s) | 89.62 ± 5.64 | 47.24 ± 7.29 | −47.3% |
| Peak RSS | 22.45 GB | 34.24 GB | +52.5% |

Qwen3.6 barely moved on generation (89.6 vs 86.7 t/s) and held its 16k
prompt processing, while Qwen4 lost about 31% on both. Its 4k number dropped
for both models, so the relative gap stayed around −23% to −26%. That is not just
machine-wide thermal throttling: on a 64 GB machine with normal desktop load,
the 34 GB model leaves much less headroom, and the benchmark starts paging.
Expect a wider spread and a worse experience with Qwen4 when other
applications are open.

## API and tool calling

`llama-server` with `--jinja`, thinking disabled via the request body's
`chat_template_kwargs` (`{"enable_thinking": false}`).

| Check | Qwen3.6 | Qwen4 |
|---|---|---|
| Plain chat `Reply with exactly: OK` | `OK`, 2 completion tokens | `OK`, 2 completion tokens |
| Tool call `get_weather` | finish `tool_calls`, 26 tokens, 92.0 t/s | finish `tool_calls`, 37 tokens, 70.6 t/s |
| Tool arguments | `{"city":"Paris"}` | `{"city":"Paris"}` |
| Visible content before the call | none | "I'll check the current weather in Paris for you." |

Both models emitted valid OpenAI-style `tool_calls`; neither needed special
prompting. These are single samples, not a throughput measurement.

## Running it through rnes

Two rnes-specific details surfaced, both worth knowing before trying the
model:

1. **The catalog name is `:Q4_K_M`, not `:UD-Q4_K_M`.** The HF folder is
   `UD-Q4_K_M/`, and `llama download -hf ...:UD-Q4_K_M` accepts that name, but
   llama.cpp lists the cached model as
   `unsloth/Qwen4-35B-A3B-GGUF:Q4_K_M`. Passing `:UD-Q4_K_M` to
   `rnes -model` makes rnes download the files and then fail with "still not
   served". Use the catalog name.

2. **The default router context OOMs.** `rnes` starts `llama serve` without a
   context size, so llama.cpp uses the model's native 1,048,576-token
   context: the router logged `n_slots = 4, n_ctx_slot = 1041664`. With 34 GB
   of weights that fails on the first request:

   ```
   ggml_metal_synchronize: error: command buffer 6 failed with status 5
   error: Insufficient Memory (00000008:kIOGPUCommandBufferCallbackErrorOutOfMemory)
   ```

   `rnes` has no context flag, but llama.cpp reads `LLAMA_ARG_CTX_SIZE` from
   the environment, so a fresh session works:

   ```sh
   LLAMA_ARG_CTX_SIZE=131072 rnes -model unsloth/Qwen4-35B-A3B-GGUF:Q4_K_M
   ```

   Tested values through rnes with the model loaded and a chat request:
   `32768`, `131072` and `262144` all worked (`n_ctx_slot` matched the value,
   four slots, unified KV); the native 1,048,576 per slot did not. 131072
   gives a coding session plenty of room and leaves headroom. If rnes reuses
   an already-running `llama-server` (default port 8080), the environment
   variable has no effect on it: start that server with `--ctx-size 131072`
   or use a different `-port` so rnes starts its own.

With the context cap, the full path worked: rnes started the router,
discovered the model, merged it into the generated opencode config as
`llama-cpp/unsloth/Qwen4-35B-A3B-GGUF:Q4_K_M`, and a request through that
provider returned `OK`.

## Reproduce

```sh
brew upgrade llama.cpp          # 1.1.1 build 12977 has qwen4exp
llama download -hf unsloth/Qwen4-35B-A3B-GGUF:UD-Q4_K_M

MODEL=$(ls ~/.cache/huggingface/hub/models--unsloth--Qwen4-35B-A3B-GGUF/snapshots/*/UD-Q4_K_M/Qwen4-35B-A3B-UD-Q4_K_M-00001-of-00002.gguf)
llama-bench -m "$MODEL" -p 512,4096,16384 -n 128 -r 3 -o md

LLAMA_ARG_CTX_SIZE=131072 rnes -model unsloth/Qwen4-35B-A3B-GGUF:Q4_K_M
```

## Caveats

- **No quality evaluation.** Token throughput says nothing about whether
  Qwen4 writes better code or uses fewer tokens per task. The model card
  claims better token efficiency and stronger long-horizon agentic work; that
  needs the same task run against both models, which this round deliberately
  skipped.
- **Quant is matched by class, not byte-for-byte.** Both are Unsloth Dynamic
  Q4_K_M, but Qwen4's file also carries the 20 B n-gram embedding that makes
  it 12 GiB larger. That is intrinsic to this model, not an unfair quant
  choice.
- **MTP is not enabled.** The repo ships optional MTP heads (240 MB for
  Q4_K_M) for speculative decoding. Downloading one and passing the MTP flags
  would raise generation throughput; neither model was benchmarked with it.
- **Vision is untested.** `llama download` fetched the BF16 mmproj, but the
  benchmark and tool-call checks were text-only.
- **Engram SSD offload / Unsloth Desktop is not used.** The model card
  mentions offloading the n-gram embedding to SSD to run 3-bit on 18 GB. This
  test used plain llama.cpp with the full quant resident.
- **One machine, two runs each, uncontrolled desktop load.** The second run
  shows how much the numbers move under memory pressure; treat them as
  indicative, not lab-grade. A cooler, empty machine would likely land closer
  to the first-run column for both models.
