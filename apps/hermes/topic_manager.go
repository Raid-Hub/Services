package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	rdb "raidhub/lib/database/redis"
	"raidhub/lib/messaging/processing"
	"raidhub/lib/messaging/rabbit"
	"raidhub/lib/monitoring/hermes_metrics"
	"raidhub/lib/utils"
	"raidhub/lib/utils/logging"
	"raidhub/lib/utils/sentry"
	"raidhub/lib/web/bungie"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Shared delayed exchange for all retry messages; queues bind with routing key = queue name
const delayedExchangeName = "hermes.delayed"

// verifyDelayedMessageExchangePlugin ensures rabbitmq_delayed_message_exchange is active
// by declaring the delayed exchange. Fails fast at startup if the plugin is not enabled.
func verifyDelayedMessageExchangePlugin() error {
	ch, err := rabbit.Conn.Channel()
	if err != nil {
		return fmt.Errorf("failed to get channel for delayed exchange verification: %w", err)
	}
	defer ch.Close()

	err = ch.ExchangeDeclare(
		delayedExchangeName,
		"x-delayed-message",
		true,
		false,
		false,
		false,
		amqp.Table{"x-delayed-type": "direct"},
	)
	if err != nil {
		return fmt.Errorf("rabbitmq_delayed_message_exchange plugin is not active (enable with: rabbitmq-plugins enable rabbitmq_delayed_message_exchange): %w", err)
	}
	return nil
}

// scalingState tracks the state for dead zone and cooldown logic
type scalingState struct {
	lastScaleTime         time.Time
	lastQueueDepth        int
	lastScaleDirection    string // "up", "down", "none"
	consecutiveChecksUp   int
	consecutiveChecksDown int
	cachedQueueDepth      int       // Cached queue depth for fallback
	cachedQueueDepthTime  time.Time // When cached depth was retrieved
}

// TopicManager manages a single topic with self-scaling worker goroutines
type TopicManager struct {
	topic  processing.Topic
	config processing.TopicConfig
	ctx    context.Context
	apiWG  *utils.ReadOnlyWaitGroup
	chains *processing.RetryChains

	// All fields are private to encapsulate the manager's internal state
	activeWorkers int
	workers       map[int]*Worker // Map of worker ID to Worker struct
	mutex         sync.RWMutex
	logger        logging.Logger

	// Scaling state for dead zone and cooldown
	scalingState scalingState
	scalingMutex sync.Mutex // Separate mutex for scaling state to avoid blocking worker operations

	// Dedicated channel for queue depth checks (reused, thread-safe)
	depthCheckChannel *amqp.Channel
	depthChannelMutex sync.RWMutex
}

func (tm *TopicManager) addTopicFields(fields map[string]any) map[string]any {
	if fields == nil {
		fields = make(map[string]any)
	}
	fields["topic"] = tm.config.QueueName
	return fields
}

// Info logs a structured informational message
func (tm *TopicManager) Info(message string, fields map[string]any) {
	tm.logger.Info(message, tm.addTopicFields(fields))
}

func (tm *TopicManager) Debug(message string, fields map[string]any) {
	tm.logger.Debug(message, tm.addTopicFields(fields))
}

func (tm *TopicManager) Warn(message string, err error, fields map[string]any) {
	tm.logger.Warn(message, err, tm.addTopicFields(fields))
}

func (tm *TopicManager) Error(message string, err error, fields map[string]any) {
	tm.logger.Error(message, err, tm.addTopicFields(fields))
}

// GetInitialWorkers returns the initial worker count for this topic
func (tm *TopicManager) GetInitialWorkers() int {
	return tm.config.DesiredWorkers
}

func (tm *TopicManager) Context() context.Context {
	return tm.ctx
}

// Stop gracefully stops all workers and waits for them to finish
func (tm *TopicManager) WaitForWorkersToFinish() {
	// Wait until context is cancelled
	<-tm.Context().Done()

	tm.mutex.Lock()
	tm.Debug("WAITING_FOR_WORKERS_TO_FINISH", nil)
	for _, worker := range tm.workers {
		worker.Wait()
	}
	tm.Debug("WORKERS_FINISHED", nil)
	tm.mutex.Unlock()
}

// startTopicManager starts a TopicManager with self-scaling worker goroutines
func startTopicManager(topic processing.Topic, ctx context.Context) (*TopicManager, error) {
	// Get the topic config directly from the topic
	topicConfig := topic.Config

	// Set default scaling configuration if not specified
	if topicConfig.ScaleUpThreshold == 0 {
		topicConfig.ScaleUpThreshold = 100 // Scale up when queue has 100+ messages
	}
	if topicConfig.ScaleDownThreshold == 0 {
		topicConfig.ScaleDownThreshold = 10 // Scale down when queue has <10 messages
	}
	if topicConfig.ScaleUpPercent == 0 {
		topicConfig.ScaleUpPercent = 0.2 // Add 20% more workers
	}
	if topicConfig.ScaleDownPercent == 0 {
		topicConfig.ScaleDownPercent = 0.1 // Remove 10% of workers
	}
	if topicConfig.ScaleCheckInterval == 0 {
		topicConfig.ScaleCheckInterval = 5 * time.Minute
	}

	// Set default cooldown period
	if topicConfig.ScaleCooldown == 0 {
		topicConfig.ScaleCooldown = 2 * time.Minute // Don't scale again within 2 minutes
	}

	// Set default max workers per step
	if topicConfig.MaxWorkersPerStep == 0 {
		topicConfig.MaxWorkersPerStep = 10 // Add/remove at most 10 workers per step
	}

	// Set default min workers per step
	if topicConfig.MinWorkersPerStep == 0 {
		topicConfig.MinWorkersPerStep = 1 // Always add/remove at least 1 worker
	}

	// Set default consecutive checks required
	if topicConfig.ConsecutiveChecksUp == 0 {
		topicConfig.ConsecutiveChecksUp = 2 // Require 2 checks (10 minutes) before scaling up
	}
	if topicConfig.ConsecutiveChecksDown == 0 {
		topicConfig.ConsecutiveChecksDown = 3 // Require 3 checks (15 minutes) before scaling down (more conservative)
	}

	// Ensure MinWorkers is at least 1 to prevent scaling to 0
	if topicConfig.MinWorkers < 1 {
		topicConfig.MinWorkers = 1
	}

	// Get API availability monitor if needed
	var apiWG *utils.ReadOnlyWaitGroup
	if len(topicConfig.BungieSystemDeps) > 0 {
		apiWG = bungie.GetCompositeAPIAvailabilityMonitor(topicConfig.BungieSystemDeps)
	}

	topicManager := &TopicManager{
		topic:         topic,
		activeWorkers: 0,
		workers:       make(map[int]*Worker),
		config:        topicConfig,
		logger:        HermesLogger,
		scalingState: scalingState{
			lastScaleDirection: "none",
		},
		ctx:   ctx,
		apiWG: apiWG,
	}
	if topicConfig.DedupeKey != nil {
		topicManager.chains = processing.NewRetryChains(processing.NewRedisChainStore(rdb.Client))
	}

	// Start with initial worker count
	err := topicManager.scaleToInitial(topicConfig.DesiredWorkers)
	if err != nil {
		return nil, err
	}

	// Export initial worker count metric
	hermes_metrics.QueueWorkerCount.WithLabelValues(topicConfig.QueueName).Set(float64(topicConfig.DesiredWorkers))

	// Start goroutine to manually cancel all workers when TopicManager context is cancelled
	go topicManager.handleShutdown()

	// Start self-scaling monitor
	go func() {
		topicManager.monitorSelfScaling()
	}()

	return topicManager, nil
}

// scaleToInitial scales to the target number of workers during initial startup (no logging)
func (tm *TopicManager) scaleToInitial(targetWorkers int) error {
	return tm.scaleToInternal(targetWorkers, true)
}

// scaleTo scales to the target number of workers
func (tm *TopicManager) scaleTo(targetWorkers int) error {
	return tm.scaleToInternal(targetWorkers, false)
}

// scaleToInternal scales to the target number of workers
func (tm *TopicManager) scaleToInternal(targetWorkers int, isInitial bool) error {
	tm.mutex.Lock()
	defer tm.mutex.Unlock()

	// Ensure we stay within min/max bounds
	if targetWorkers < tm.config.MinWorkers {
		targetWorkers = tm.config.MinWorkers
	}
	// CRITICAL SAFEGUARD: Never allow scaling to 0 workers under any circumstances
	if targetWorkers < 1 {
		targetWorkers = 1
	}
	if targetWorkers > tm.config.MaxWorkers {
		targetWorkers = tm.config.MaxWorkers
	}

	currentWorkers := tm.activeWorkers

	if targetWorkers > currentWorkers {
		// Scale up - add workers. Release mutex around startWorkerGoroutine so waitForWorkerLifecycle
		// can acquire the lock if a worker dies during scale-up (avoids deadlock).
		for i := currentWorkers; i < targetWorkers; i++ {
			tm.mutex.Unlock()
			worker, err := tm.startWorkerGoroutine(i)
			tm.mutex.Lock()
			if err != nil {
				tm.Warn("WORKER_START_ERROR", err, map[string]any{
					"worker_id": i,
				})
				continue
			}
			tm.workers[i] = worker
			tm.activeWorkers++
			go tm.waitForWorkerLifecycle(worker)
		}
		if !isInitial {
			tm.Info("WORKERS_SCALED_UP", map[string]any{
				logging.FROM: currentWorkers,
				logging.TO:   tm.activeWorkers,
			})
			// Update metrics
			hermes_metrics.QueueWorkerCount.WithLabelValues(tm.config.QueueName).Set(float64(tm.activeWorkers))
		}
	} else if targetWorkers < currentWorkers {
		// Scale down - remove workers
		for i := currentWorkers - 1; i >= targetWorkers; i-- {
			if w, exists := tm.workers[i]; exists {
				w.ScaleIn() // Cancel the context
				delete(tm.workers, i)
				tm.activeWorkers--
			}
		}
		if !isInitial {
			tm.Info("WORKERS_SCALED_DOWN", map[string]any{
				logging.FROM: currentWorkers,
				logging.TO:   tm.activeWorkers,
			})
			// Update metrics
			hermes_metrics.QueueWorkerCount.WithLabelValues(tm.config.QueueName).Set(float64(tm.activeWorkers))
		}
	}

	return nil
}

// startWorkerGoroutine opens a new RabbitMQ channel, declares queue/bind/consume, and starts Run.
// The caller must set tm.workers[id] and then call go waitForWorkerLifecycle(worker) so recovery sees the worker in the map.
func (tm *TopicManager) startWorkerGoroutine(workerID int) (*Worker, error) {
	ch, err := rabbit.Conn.Channel()
	if err != nil {
		return nil, err
	}

	// Declare queue
	q, err := ch.QueueDeclare(
		tm.config.QueueName,
		true,  // durable
		false, // delete when unused
		false, // exclusive
		false, // no-wait
		nil,   // arguments
	)

	if err != nil {
		ch.Close()
		return nil, err
	}

	// Declare shared delayed exchange for retry messages (idempotent - first caller creates it)
	err = ch.ExchangeDeclare(
		delayedExchangeName,
		"x-delayed-message", // type - requires rabbitmq_delayed_message_exchange plugin
		true,                // durable
		false,               // auto-deleted
		false,               // internal
		false,               // no-wait
		amqp.Table{
			"x-delayed-type": "direct", // The actual exchange type to use after delay
		},
	)
	if err != nil {
		ch.Close()
		return nil, err
	}

	// Bind queue to shared delayed exchange (routing key = queue name for correct delivery)
	err = ch.QueueBind(
		q.Name,
		q.Name,
		delayedExchangeName,
		false, // no-wait
		nil,   // args
	)
	if err != nil {
		ch.Close()
		return nil, err
	}

	// Set QoS if needed
	if tm.config.KeepInReady {
		prefetch := max(1, tm.config.PrefetchCount)
		err = ch.Qos(prefetch, 0, false)
		if err != nil {
			ch.Close()
			return nil, err
		}
	}

	msgs, err := ch.Consume(
		q.Name,
		"",    // consumer
		false, // auto-ack
		false, // exclusive
		false, // no-local
		false, // no-wait
		nil,   // args
	)
	if err != nil {
		ch.Close()
		return nil, err
	}

	// Create worker context independently - TopicManager will manually cancel it on shutdown
	workerCtx, workerCancel := context.WithCancelCause(context.Background())

	// Create Worker struct for this goroutine
	// Use the managerConfig which already has the API availability wait group if enabled

	worker := &Worker{
		ID:                  workerID,
		QueueName:           tm.config.QueueName,
		wg:                  tm.apiWG,
		Topic:               tm.topic,
		logger:              HermesLogger,
		ctx:                 workerCtx,
		cancel:              workerCancel,
		amqpChannel:         ch,
		channel:             msgs,
		processor:           tm.topic.Processor,
		done:                make(chan struct{}),
		delayedExchangeName: delayedExchangeName,
	}

	if tm.topic.Config.DedupeKey != nil {
		worker.chains = tm.chains
	}

	// Start worker goroutine with panic recovery (caller registers waitForWorkerLifecycle after tm.workers[id] is set)
	sentry.Go(worker.Run)

	return worker, nil
}

// waitForWorkerLifecycle replaces a worker whose AMQP consumer channel closed unexpectedly
// (Run exits with context still active). Intentional shutdown/autoscale/scale-down is ignored.
func (tm *TopicManager) waitForWorkerLifecycle(w *Worker) {
	<-w.Done()

	tm.mutex.Lock()
	if _, exists := tm.workers[w.ID]; !exists {
		tm.mutex.Unlock()
		return
	}
	// Shutdown or other cancellation: worker stays in map until WaitForWorkersToFinish.
	if w.Context().Err() != nil || tm.Context().Err() != nil {
		tm.mutex.Unlock()
		return
	}

	delete(tm.workers, w.ID)
	tm.activeWorkers--
	tm.mutex.Unlock()

	const maxAttempts = 3
	var replacement *Worker
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if tm.Context().Err() != nil {
			return
		}
		replacement, err = tm.startWorkerGoroutine(w.ID)
		if err == nil {
			break
		}
		if attempt < maxAttempts {
			time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
		}
	}

	tm.mutex.Lock()
	defer tm.mutex.Unlock()

	if err != nil {
		tm.Error("WORKER_RECOVERY_FAILED", err, map[string]any{
			"worker_id": w.ID,
			"attempts":  maxAttempts,
		})
		hermes_metrics.QueueWorkerCount.WithLabelValues(tm.config.QueueName).Set(float64(tm.activeWorkers))
		return
	}

	if tm.Context().Err() != nil {
		replacement.cancel(context.Cause(tm.Context()))
		hermes_metrics.QueueWorkerCount.WithLabelValues(tm.config.QueueName).Set(float64(tm.activeWorkers))
		return
	}

	tm.workers[w.ID] = replacement
	tm.activeWorkers++
	hermes_metrics.QueueWorkerCount.WithLabelValues(tm.config.QueueName).Set(float64(tm.activeWorkers))

	tm.Info("WORKER_RECOVERED_AFTER_CHANNEL_CLOSE", map[string]any{
		"worker_id": w.ID,
	})

	go tm.waitForWorkerLifecycle(replacement)
}

// monitorSelfScaling monitors queue depth and scales workers with improved dead zone and cooldown logic
func (tm *TopicManager) monitorSelfScaling() {
	ticker := time.NewTicker(tm.config.ScaleCheckInterval)
	defer ticker.Stop()

	for range ticker.C {
		queueDepth, err := tm.getQueueDepthWithRetry()
		if err != nil {
			tm.logger.Error("QUEUE_DEPTH_ERROR", err, nil)
			// Use cached queue depth as fallback if available and recent (< 2 check intervals)
			tm.scalingMutex.Lock()
			cachedDepth := tm.scalingState.cachedQueueDepth
			cacheAge := time.Since(tm.scalingState.cachedQueueDepthTime)
			maxCacheAge := tm.config.ScaleCheckInterval * 2
			tm.scalingMutex.Unlock()

			if cachedDepth > 0 && cacheAge < maxCacheAge {
				tm.Warn("USING_CACHED_QUEUE_DEPTH", nil, map[string]any{
					"cached_depth": cachedDepth,
					"cache_age":    cacheAge.String(),
				})
				queueDepth = cachedDepth
			} else {
				// No valid cached value, skip this check
				continue
			}
		} else {
			// Successfully retrieved queue depth, cache it
			tm.scalingMutex.Lock()
			tm.scalingState.cachedQueueDepth = queueDepth
			tm.scalingState.cachedQueueDepthTime = time.Now()
			tm.scalingMutex.Unlock()
		}

		tm.mutex.RLock()
		currentWorkers := tm.activeWorkers
		tm.mutex.RUnlock()

		// Export metrics
		hermes_metrics.QueueDepth.WithLabelValues(tm.config.QueueName).Set(float64(queueDepth))
		hermes_metrics.QueueWorkerCount.WithLabelValues(tm.config.QueueName).Set(float64(currentWorkers))

		// Check if scaling should happen with dead zone and cooldown
		shouldScale, direction, targetWorkers := tm.shouldScaleWorkers(queueDepth, currentWorkers)
		if !shouldScale {
			continue
		}

		tm.Info("SCALING_WORKERS", map[string]any{
			logging.QUEUE_DEPTH: queueDepth,
			logging.FROM:        currentWorkers,
			logging.TO:          targetWorkers,
			"direction":         direction,
		})

		// Record scaling decision metric
		hermes_metrics.QueueScalingDecisions.WithLabelValues(tm.config.QueueName, direction).Inc()

		err = tm.scaleTo(targetWorkers)
		if err != nil {
			tm.Warn("SCALING_FAILED", err, map[string]any{
				"target_workers": targetWorkers,
			})
		} else {
			// Update scaling state after successful scaling
			tm.scalingMutex.Lock()
			tm.scalingState.lastScaleTime = time.Now()
			tm.scalingState.lastScaleDirection = direction
			tm.scalingState.lastQueueDepth = queueDepth
			tm.scalingState.consecutiveChecksUp = 0
			tm.scalingState.consecutiveChecksDown = 0
			tm.scalingMutex.Unlock()
		}
	}
}

// shouldScaleWorkers determines if scaling should happen based on dead zone, hysteresis, and cooldown
func (tm *TopicManager) shouldScaleWorkers(queueDepth, currentWorkers int) (bool, string, int) {
	tm.scalingMutex.Lock()
	defer tm.scalingMutex.Unlock()

	now := time.Now()

	// Check cooldown period: don't scale again within ScaleCooldown
	if now.Sub(tm.scalingState.lastScaleTime) < tm.config.ScaleCooldown {
		return false, "none", currentWorkers
	}

	// Large backlog fast path: react on the first depth check, add MaxWorkersPerStep per cooldown
	if tm.config.LargeBacklogThreshold > 0 &&
		queueDepth >= tm.config.LargeBacklogThreshold &&
		currentWorkers < tm.config.MaxWorkers {
		workersToAdd := min(tm.config.MaxWorkers-currentWorkers, tm.config.MaxWorkersPerStep)
		targetWorkers := currentWorkers + workersToAdd
		tm.scalingState.lastQueueDepth = queueDepth
		tm.scalingState.lastScaleDirection = "up"
		tm.scalingState.consecutiveChecksUp = 0
		tm.scalingState.consecutiveChecksDown = 0
		return true, "up", targetWorkers
	}

	// Check if we should scale up (using hysteresis)
	if queueDepth > tm.config.ScaleUpThreshold && currentWorkers < tm.config.MaxWorkers {
		// Require consecutive checks above threshold
		if tm.scalingState.lastScaleDirection != "up" || tm.scalingState.lastQueueDepth <= tm.config.ScaleUpThreshold {
			tm.scalingState.consecutiveChecksUp = 1
		} else {
			tm.scalingState.consecutiveChecksUp++
		}
		tm.scalingState.lastQueueDepth = queueDepth
		tm.scalingState.lastScaleDirection = "up"

		if tm.scalingState.consecutiveChecksUp >= tm.config.ConsecutiveChecksUp {
			// Calculate workers to add with bounds
			workersToAdd := max(tm.config.MinWorkersPerStep, int(float64(currentWorkers)*tm.config.ScaleUpPercent))
			workersToAdd = min(workersToAdd, tm.config.MaxWorkersPerStep)
			targetWorkers := min(currentWorkers+workersToAdd, tm.config.MaxWorkers)
			return true, "up", targetWorkers
		}
		return false, "up", currentWorkers
	}

	// Check if we should scale down (using hysteresis - more conservative)
	if queueDepth < tm.config.ScaleDownThreshold && currentWorkers > tm.config.MinWorkers {
		// Require consecutive checks below threshold (more checks for scale-down)
		if tm.scalingState.lastScaleDirection != "down" || tm.scalingState.lastQueueDepth >= tm.config.ScaleDownThreshold {
			tm.scalingState.consecutiveChecksDown = 1
		} else {
			tm.scalingState.consecutiveChecksDown++
		}
		tm.scalingState.lastQueueDepth = queueDepth
		tm.scalingState.lastScaleDirection = "down"

		if tm.scalingState.consecutiveChecksDown >= tm.config.ConsecutiveChecksDown {
			// Calculate workers to remove with bounds
			workersToRemove := max(tm.config.MinWorkersPerStep, int(float64(currentWorkers)*tm.config.ScaleDownPercent))
			workersToRemove = min(workersToRemove, tm.config.MaxWorkersPerStep)
			targetWorkers := max(currentWorkers-workersToRemove, tm.config.MinWorkers)
			return true, "down", targetWorkers
		}
		return false, "down", currentWorkers
	}

	// Queue depth is in dead zone (between ScaleDownThreshold and ScaleUpThreshold)
	// Reset consecutive checks
	tm.scalingState.consecutiveChecksUp = 0
	tm.scalingState.consecutiveChecksDown = 0
	tm.scalingState.lastQueueDepth = queueDepth
	tm.scalingState.lastScaleDirection = "none"
	return false, "none", currentWorkers
}

// getQueueDepthChannel gets or creates a dedicated channel for queue depth checks
// This channel is ONLY used for QueueDeclare (read-only) - it never consumes messages.
// Workers have their own separate channels for consuming.
func (tm *TopicManager) getQueueDepthChannel() (*amqp.Channel, error) {
	tm.depthChannelMutex.RLock()
	if tm.depthCheckChannel != nil {
		ch := tm.depthCheckChannel
		tm.depthChannelMutex.RUnlock()
		return ch, nil
	}
	tm.depthChannelMutex.RUnlock()

	// Need to create a new channel
	tm.depthChannelMutex.Lock()
	defer tm.depthChannelMutex.Unlock()

	// Double-check after acquiring write lock
	if tm.depthCheckChannel != nil {
		return tm.depthCheckChannel, nil
	}

	// Create new channel
	ch, err := rabbit.Conn.Channel()
	if err != nil {
		return nil, err
	}
	tm.depthCheckChannel = ch
	return ch, nil
}

// getQueueDepthWithRetry gets the current queue depth with exponential backoff retry
// Uses a dedicated reusable channel for consistency
func (tm *TopicManager) getQueueDepthWithRetry() (int, error) {
	maxRetries := 3
	baseDelay := 100 * time.Millisecond

	for attempt := 0; attempt < maxRetries; attempt++ {
		queueDepth, err := tm.getQueueDepth()
		if err == nil {
			// Success - reset failure tracking if we had retries
			if attempt > 0 {
				tm.logger.Info("QUEUE_DEPTH_RETRY_SUCCESS", map[string]any{
					"attempt": attempt + 1,
				})
			}
			return queueDepth, nil
		}

		// If channel is closed, invalidate it
		if err == amqp.ErrClosed {
			tm.depthChannelMutex.Lock()
			tm.depthCheckChannel = nil
			tm.depthChannelMutex.Unlock()
		}

		// If this isn't the last attempt, wait before retrying
		if attempt < maxRetries-1 {
			delay := baseDelay * time.Duration(1<<uint(attempt)) // Exponential backoff: 100ms, 200ms, 400ms
			tm.logger.Warn("QUEUE_DEPTH_RETRY", err, map[string]any{
				"attempt":     attempt + 1,
				"max_retries": maxRetries,
				"delay_ms":    delay.Milliseconds(),
			})
			time.Sleep(delay)
		}
	}

	// All retries failed
	return 0, fmt.Errorf("failed to get queue depth after %d attempts", maxRetries)
}

// getQueueDepth gets the current queue depth using a reusable channel
// NOTE: QueueDeclare does NOT consume messages - it only returns queue metadata.
// This channel is never used for consuming, only for checking queue depth.
func (tm *TopicManager) getQueueDepth() (int, error) {
	ch, err := tm.getQueueDepthChannel()
	if err != nil {
		return 0, err
	}

	q, err := ch.QueueDeclare(
		tm.config.QueueName,
		true,  // durable
		false, // delete when unused
		false, // exclusive
		false, // no-wait
		nil,   // arguments
	)
	if err != nil {
		// If channel error, invalidate it
		if err == amqp.ErrClosed {
			tm.depthChannelMutex.Lock()
			tm.depthCheckChannel = nil
			tm.depthChannelMutex.Unlock()
		}
		return 0, err
	}

	return q.Messages, nil
}

// handleShutdown watches the TopicManager context and manually cancels all workers when shutdown is requested
func (tm *TopicManager) handleShutdown() {
	<-tm.Context().Done()
	cause := context.Cause(tm.Context())

	tm.mutex.Lock()
	defer tm.mutex.Unlock()

	reason := "unknown"
	if cause != nil {
		reason = cause.Error()
	}
	tm.Debug("CANCELLING_ALL_WORKERS", map[string]any{
		logging.REASON: reason,
	})

	// Manually cancel all worker contexts with the shutdown cause
	for _, worker := range tm.workers {
		worker.cancel(cause)
	}

	// Close the queue depth check channel
	tm.depthChannelMutex.Lock()
	if tm.depthCheckChannel != nil {
		tm.depthCheckChannel.Close()
		tm.depthCheckChannel = nil
	}
	tm.depthChannelMutex.Unlock()
}
