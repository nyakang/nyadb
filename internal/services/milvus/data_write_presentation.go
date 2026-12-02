package milvus

import "github.com/nyakang/nyadb/internal/db/contract"

func writePresentation() *contract.DataMutationPresentation {
	return &contract.DataMutationPresentation{
		Title:        "确认 Milvus 实体写入",
		Hint:         "Upsert 替换完整实体，可能重置省略字段；每条请求独立执行，没有事务或原子比较写入。动态数值与 null 可能被服务端转换；未知回执保留并禁止重放。",
		PreviewLabel: "Milvus 原生实体写入完整预览", HistoryLabel: "已确认的 Milvus 实体写入",
		CreateLabel: "Upsert 新实体（非原子新增）", UpdateLabel: "Upsert 完整原始实体", DeleteLabel: "删除原始实体",
	}
}
func writeReceiptPresentation() *contract.NativeWriteReceiptPresentation {
	return &contract.NativeWriteReceiptPresentation{
		Title: "Milvus 原生写入回执", JSONLabel: "Milvus 原生写入回执 JSON",
		Hint:           "每条请求独立确认；已确认的写入不会回滚。不确定回执禁止重放，后续读取不能替代原始确认。",
		ExportFilename: "milvus-write-receipt.json",
	}
}

func autoIDWritePresentation() *contract.DataMutationPresentation {
	p := writePresentation()
	p.Hint = "此集合自动生成主键。新增省略主键；Upsert 使用原主键定位实体，但会删除旧主键并生成新主键。每条请求独立执行；请核对原始回执中的新主键，未知结果禁止重放。"
	p.CreateLabel = "新增实体（服务端生成主键）"
	p.UpdateLabel = "替换原始实体并生成新主键"
	return p
}
