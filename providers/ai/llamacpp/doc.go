// Package llamacpp is the local-model package (specs/029-ai-diagnosis
// plan decision 14): llama.cpp's llama-server in the cluster, serving one
// small model on an OpenAI-compatible endpoint for the built-in runner.
// It is offered only where a node has a GPU with room for the model
// (core/ai.TierFor); serendipd reaches it through the port-forward.
package llamacpp
