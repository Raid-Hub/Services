package queueworkers

import (
	"encoding/json"
	"fmt"
	"raidhub/lib/messaging/messages"
	"raidhub/lib/messaging/processing"
	"raidhub/lib/messaging/routing"
	"raidhub/lib/services/character"
	"raidhub/lib/utils/logging"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// CharacterFillTopic creates a new character fill topic
func CharacterFillTopic() processing.Topic {
	return processing.NewTopic(processing.TopicConfig{
		QueueName:             routing.CharacterFill,
		MinWorkers:            2,
		MaxWorkers:            15,
		DesiredWorkers:        4,
		KeepInReady:           true,
		PrefetchCount:         1,
		ScaleUpThreshold:      100,
		LargeBacklogThreshold: 1000,
		ScaleDownThreshold:    50,
		ScaleUpPercent:        0.5,
		ScaleDownPercent:      0.1,
		ScaleCheckInterval:    30 * time.Second,
		ScaleCooldown:         15 * time.Second,
		MinWorkersPerStep:     2,
		MaxWorkersPerStep:     4,
		ConsecutiveChecksUp:   1,
		ConsecutiveChecksDown: 3,
		BungieSystemDeps:      []string{"Destiny2", "D2Characters"},
		MaxRetryCount:         BungieBlockRetryCeiling,
		RetryDelay:            processing.ExponentialRetryDelay(5 * time.Minute),
		DedupeKey:             characterFillDedupeKey,
	}, processCharacterFill)
}

// processCharacterFill handles character fill messages
func processCharacterFill(worker processing.WorkerInterface, message amqp.Delivery) error {
	request, err := processing.ParseJSONUnretryable[messages.CharacterFillMessage](worker, message.Body)
	if err != nil {
		return err
	}
	fields := map[string]any{
		logging.MEMBERSHIP_ID: request.MembershipId,
		logging.CHARACTER_ID:  request.CharacterId,
		logging.INSTANCE_ID:   request.InstanceId,
	}
	worker.Debug("PROCESSING_CHARACTER_FILL", fields)

	// Call character fill logic
	wasFilled, err := character.Fill(worker.Context(), request.MembershipId, request.CharacterId, request.InstanceId)

	if !wasFilled && err != nil {
		return err
	}

	return nil
}

func characterFillDedupeKey(body []byte) (string, bool) {
	var request messages.CharacterFillMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return "", false
	}
	return fmt.Sprintf("%d:%d:%d", request.MembershipId, request.CharacterId, request.InstanceId), true
}
