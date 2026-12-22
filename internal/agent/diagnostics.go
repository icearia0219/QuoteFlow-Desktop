package agent

// Only internal, allowlisted codes may enter the report or the correction prompt.
// Never return provider response bodies, tool argument strings or transport errors.
type problem string

func (p problem) Error() string { return string(p) }

func problemCode(err error) string {
	if p, ok := err.(problem); ok {
		return string(p)
	}
	return "provider"
}

func diagnosis(err error) string {
	switch problemCode(err) {
	case "no_tool":
		return "模型未返回工具调用。"
	case "no_match":
		return "商品查询未命中测试商品。"
	case "truncated":
		return "模型响应达到长度上限，工具调用未完成。"
	case "response":
		return "模型服务返回的数据无法解析。"
	case "unexpected_tool":
		return "模型调用的工具或调用顺序与要求不符。"
	case "invalid_call":
		return "模型返回的工具调用格式无效。"
	case "query":
		return "商品查询缺少有效的关键词。"
	case "sku":
		return "提案货号重复，或与查询结果、客户原文不符。"
	case "evidence":
		return "提案引用的内容与客户原文不符。"
	case "schema":
		return "工具参数格式错误，请按工具定义填写必需字段，不要附加其他字段。"
	case "missing_item":
		return "提案遗漏了客户明确要求的商品。"
	case "quantity":
		return "提案数量或单位与客户原文不符。"
	case "action":
		return "提案中的数量调整方式与客户要求不符。"
	case "questions":
		return "测试提案仍有待确认的问题。"
	case "amount":
		return "测试报价的商品、数量或阶梯价合计不符合预期。"
	case "repeat_tool":
		return "模型反复查询同一内容，已停止重复调用。"
	case "limit":
		return "模型调用次数达到上限。"
	case "timeout":
		return "等待模型响应超时，请稍后重试。"
	default:
		return "模型服务请求失败，请检查连接或模型配置。"
	}
}

func (p *Probe) expectedTool() string {
	if len(p.Tools) == 0 {
		return "search_products"
	}
	return "propose"
}
