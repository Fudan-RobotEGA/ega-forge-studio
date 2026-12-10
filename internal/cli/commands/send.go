package commands

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/protocol"
)

var hexPayloadPattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{2})*$`)

func newDebugSendCommand(settings *utils.Options) *cobra.Command {
	var flags *utils.ConnectionFlags
	var idText, hexPayload, textPayload string

	command := &cobra.Command{
		Use:   "send",
		Short: "发送一条 Debug 协议消息",
		RunE: func(cmd *cobra.Command, _ []string) error {
			messageID, err := strconv.ParseInt(idText, 0, 32)
			if err != nil || messageID < 0 || messageID > 0xff {
				return errors.New("消息 ID 必须是 0x00 到 0xff")
			}
			hasHex := cmd.Flags().Changed("hex")
			hasText := cmd.Flags().Changed("text")
			if hasHex && hasText {
				return errors.New("--text 与 --hex 只能选一个")
			}
			var payload []byte
			switch {
			case hasText:
				payload = []byte(textPayload)
			case hasHex:
				if !hexPayloadPattern.MatchString(hexPayload) {
					return errors.New("--hex 必须是偶数个十六进制字符")
				}
				decoded, decodeErr := hex.DecodeString(hexPayload)
				if decodeErr != nil {
					return errors.New("--hex 必须是偶数个十六进制字符")
				}
				payload = decoded
			default:
				payload = []byte{}
			}

			cfg, err := resolveConfig(settings, settings.Target)
			if err != nil {
				return err
			}
			link, err := utils.OpenDebugSerial(cmd, cfg, flags)
			if err != nil {
				return err
			}
			defer func() { _ = link.Close() }()
			if err := link.Send(protocol.BuildRaw(uint8(messageID), payload)); err != nil {
				return err
			}
			fmt.Println(utils.FormatStatus("OK", fmt.Sprintf("Debug TX [ID %s] LEN:%d HEX:%s",
				utils.FormatID(uint8(messageID)), len(payload), hex.EncodeToString(payload))))
			return nil
		},
	}
	command.Flags().StringVar(&idText, "id", "", "消息 ID，范围 0x00–0xff")
	command.Flags().StringVar(&hexPayload, "hex", "", "十六进制 payload，与 --text 二选一")
	command.Flags().StringVar(&textPayload, "text", "", "UTF-8 文本 payload，与 --hex 二选一")
	_ = command.MarkFlagRequired("id")
	flags = utils.AddConnectionFlags(command)
	return command
}
