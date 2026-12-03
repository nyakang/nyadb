package sqlworkspace

import (
	"github.com/nyakang/nyadb/locales"
	"strings"
)

func (d *Document) restRequests() bool {
	return d.commandDialect == "milvus" || d.commandDialect == "weaviate" || d.commandDialect == "chromadb" || d.commandDialect == "qdrant" || d.commandDialect == "elasticsearch" || d.commandDialect == "easysearch" || d.commandDialect == "solr" || d.commandDialect == "couchdb" || d.commandDialect == "meilisearch"
}

func (d *Document) commandText(mongo, redis, elasticsearch, easysearch, solr, couchdb, meilisearch, qdrant string) string {
	if d.dynamodb() {
		return dynamoDBCommandText(mongo)
	}
	if d.commandDialect == "milvus" {
		return strings.ReplaceAll(locales.Text(qdrant), "Qdrant", "Milvus")
	}
	if d.commandDialect == "weaviate" {
		return strings.ReplaceAll(locales.Text(qdrant), "Qdrant", "Weaviate")
	}
	if d.commandDialect == "chromadb" {
		return strings.ReplaceAll(locales.Text(qdrant), "Qdrant", "ChromaDB")
	}
	if d.commandDialect == "qdrant" {
		return locales.Text(qdrant)
	}
	if d.commandDialect == "meilisearch" {
		return locales.Text(meilisearch)
	}
	if d.commandDialect == "couchdb" {
		return locales.Text(couchdb)
	}
	if d.commandDialect == "solr" {
		return locales.Text(solr)
	}
	if d.commandDialect == "easysearch" {
		return locales.Text(easysearch)
	}
	if d.commandDialect == "elasticsearch" {
		return locales.Text(elasticsearch)
	}
	if d.commandDialect == "redis" {
		return locales.Text(redis)
	}
	return locales.Text(mongo)
}
