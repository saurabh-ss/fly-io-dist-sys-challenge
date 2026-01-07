package main

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"

	maelstrom "github.com/jepsen-io/maelstrom/demo/go"
)

// Message payload structs
type BroadcastRequest struct {
	Type    string `json:"type"`
	Message int    `json:"message"`
}

type BroadcastOkResponse struct {
	Type string `json:"type"`
}

type ReadRequest struct {
	Type string `json:"type"`
}

type ReadOkResponse struct {
	Type     string `json:"type"`
	Messages []int  `json:"messages"`
}

type TopologyRequest struct {
	Type     string              `json:"type"`
	Topology map[string][]string `json:"topology"`
}

type TopologyOkResponse struct {
	Type string `json:"type"`
}

type ReplicateRequest struct {
	Type    string `json:"type"`
	Message int    `json:"message"`
}

type ReplicateOkResponse struct {
	Type    string `json:"type"`
	Message int    `json:"message"`
}

type ReplicateBatchRequest struct {
	Type         string `json:"type"`
	MessageBatch []int  `json:"message_batch"`
}

type ReplicateBatchOkResponse struct {
	Type         string `json:"type"`
	MessageBatch []int  `json:"message_batch"`
}

func main() {
	n := maelstrom.NewNode()

	messages := map[int]struct{}{}
	var messagesMu sync.RWMutex
	var neighbors []string

	pending := map[string]map[int]struct{}{}
	var pendingMu sync.RWMutex

	n.Handle("broadcast", func(msg maelstrom.Message) error {
		var body BroadcastRequest

		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}

		messagesMu.Lock()
		_, exists := messages[body.Message]
		if !exists {
			messages[body.Message] = struct{}{}
		}
		messagesMu.Unlock()

		if !exists {
			pendingMu.Lock()
			for _, node := range n.NodeIDs() {
				if node != n.ID() && node != msg.Src {
					if pending[node] == nil {
						pending[node] = make(map[int]struct{})
					}
					pending[node][body.Message] = struct{}{}

					// Uncomment the following out for Challenge #3d: Efficient Broadcast, Part I
					// n.RPC(node, ReplicateRequest{Type: "replicate", Message: body.Message}, func(resp maelstrom.Message) error {
					// 	return nil
					// })
				}
			}
			pendingMu.Unlock()

		}

		return n.Reply(msg, BroadcastOkResponse{Type: "broadcast_ok"})
	})

	n.Handle("replicate", func(msg maelstrom.Message) error {
		var body ReplicateRequest

		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}

		messagesMu.Lock()
		_, exists := messages[body.Message]
		if !exists {
			messages[body.Message] = struct{}{}
		}
		messagesMu.Unlock()

		return n.Reply(msg, ReplicateOkResponse{
			Type:    "replicate_ok",
			Message: body.Message,
		})
	})

	n.Handle("replicate_batch", func(msg maelstrom.Message) error {
		var body ReplicateBatchRequest

		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}

		messagesMu.Lock()
		for _, message := range body.MessageBatch {
			messages[message] = struct{}{}
		}
		messagesMu.Unlock()

		return n.Reply(msg, ReplicateBatchOkResponse{
			Type:         "replicate_batch_ok",
			MessageBatch: body.MessageBatch,
		})
	})

	n.Handle("read", func(msg maelstrom.Message) error {
		var body ReadRequest

		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}

		// Extract all values from the messages map into a slice
		messagesMu.RLock()
		messageValues := make([]int, 0, len(messages))
		for key := range messages {
			messageValues = append(messageValues, key)
		}
		messagesMu.RUnlock()

		return n.Reply(msg, ReadOkResponse{
			Type:     "read_ok",
			Messages: messageValues,
		})
	})

	n.Handle("topology", func(msg maelstrom.Message) error {
		var body TopologyRequest

		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}

		// We can assume n.ID() is present in topology
		neighborList := body.Topology[n.ID()]
		neighbors = neighbors[:0]
		neighbors = append(neighbors, neighborList...)
		log.Print("Neighbors: ", neighbors)

		return n.Reply(msg, TopologyOkResponse{Type: "topology_ok"})
	})

	go func() {
		// Change the ticker value to something like 5000 for Challenge #3d: Efficient Broadcast, Part I
		ticker := time.NewTicker(1000 * time.Millisecond)
		defer ticker.Stop()

		for range ticker.C {
			pendingMu.RLock()
			total := 0
			nodesToReplicate := make(map[string][]int)
			for node, messages := range pending {
				total += len(messages)
				// Collect all pending messages for this node into a slice
				messageBatch := make([]int, 0, len(messages))
				for message := range messages {
					messageBatch = append(messageBatch, message)
				}
				if len(messageBatch) > 0 {
					nodesToReplicate[node] = messageBatch
				}
			}
			pendingMu.RUnlock()

			// Send all messages in batches using RPC
			for node, messageBatch := range nodesToReplicate {
				err := n.RPC(node, ReplicateBatchRequest{
					Type:         "replicate_batch",
					MessageBatch: messageBatch,
				}, func(resp maelstrom.Message) error {
					var respBody ReplicateBatchOkResponse
					if err := json.Unmarshal(resp.Body, &respBody); err != nil {
						return err
					}

					// Remove the messages from the pending set for this node
					pendingMu.Lock()
					if nodePending, exists := pending[resp.Src]; exists {
						for _, message := range respBody.MessageBatch {
							delete(nodePending, message)
						}
						if len(nodePending) == 0 {
							delete(pending, resp.Src)
						}
					}
					pendingMu.Unlock()

					return nil
				})
				if err != nil {
					return
				}
			}
			log.Printf("Current size of pending map: %d", total)
		}
	}()

	// Execute the node's message loop. This will run until STDIN is closed.
	if err := n.Run(); err != nil {
		log.Printf("ERROR: %s", err)
		os.Exit(1)
	}
}
