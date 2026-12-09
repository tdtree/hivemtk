package repository

import (
	"context"

	"hivemtk-user/internal/model"
)

func (r *MessageHubRepository) ListByInboxConversation(ctx context.Context, conversation *model.InboxConversation) ([]*model.MessageHub, error) {
	if r == nil || r.db == nil || conversation == nil {
		return nil, nil
	}
	var groupCount int64
	if err := r.db.WithContext(ctx).Model(&model.InboxConversation{}).
		Where("id = ? AND tenant_id = ? AND platform = ? AND account_id = ?",
			conversation.ID, conversation.TenantID, conversation.Platform, conversation.AccountID).
		Where(inboxGroupConvPredicate).Count(&groupCount).Error; err != nil {
		return nil, err
	}
	query := r.db.WithContext(ctx).Model(&model.MessageHub{}).
		Where("tenant_id = ? AND platform = ? AND account_id = ?",
			conversation.TenantID, conversation.Platform, conversation.AccountID)
	if groupCount > 0 {
		query = query.Where("conversation_id = ?", conversation.ConversationID)
	} else {
		groupConversations := r.db.WithContext(ctx).Model(&model.InboxConversation{}).
			Select("conversation_id").
			Where("tenant_id = ? AND platform = ? AND account_id = ? AND conversation_id <> ''",
				conversation.TenantID, conversation.Platform, conversation.AccountID).
			Where(inboxGroupConvPredicate)
		// 取值口径：conversation_id 是权威键，sender/receiver 身份匹配保留为兼容路径。
		// 只按 customer_id 匹配时，凡是「客户身份键」与 message_hub.sender_id 量纲不同的渠道，
		// 整条线程都会查空：收件箱列表能列出会话（会话行按会话维度写入），点进去一条消息都没有。
		// 实测（抖音桥接）：customer_id 形如 <平台ID前51字符>#<hash>，message_hub.sender_id 是原始
		// secUid/会话ID，两者永不相等。群聊分支本来就走 conversation_id，这里与之对齐。
		query = query.Where("(conversation_id = ? OR sender_id = ? OR receiver_id = ?)",
			conversation.ConversationID, conversation.CustomerID, conversation.CustomerID).
			Where("COALESCE(is_group, false) = false AND COALESCE(group_id, '') = ''").
			Where("COALESCE(conversation_id, '') NOT IN (?)", groupConversations)
	}
	var messages []*model.MessageHub
	err := query.Where(undeliveredOutboundCond, undeliveredOutboundArgs...).
		Order("sent_at DESC, id DESC").Limit(conversationContextLimit).Find(&messages).Error
	return messages, err
}
