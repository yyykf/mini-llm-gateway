package catalog

import "time"

type EndpointFamily string

const (
	EndpointChatCompletions EndpointFamily = "chat_completions"
	EndpointResponses       EndpointFamily = "responses"
	EndpointMessages        EndpointFamily = "messages"
	EndpointEmbeddings      EndpointFamily = "embeddings"
	EndpointRerank          EndpointFamily = "rerank"
)

type ProviderKind string

const (
	ProviderAzureOpenAI ProviderKind = "azure_openai"
	ProviderAnthropic   ProviderKind = "anthropic"
	ProviderJina        ProviderKind = "jina"
)

type RoutingPolicy struct {
	Strategy           string
	StickyHeader       string
	FallbackToBodyHash bool
	SessionTTL         time.Duration
}

type Model struct {
	Alias              string
	EndpointFamilies   []EndpointFamily
	AllowedDeployments []string
	Routing            RoutingPolicy
}
