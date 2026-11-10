package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"log"
	"net/http"
	"time"

	"github.com/bwmarrin/discordgo"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func renderWelcomeCard(background []byte, member *discordgo.Member, count int) ([]byte, error) {
	banner, err := png.Decode(bytes.NewReader(background))
	if err != nil {
		return nil, err
	}

	const width = 960
	bannerHeight := width * banner.Bounds().Dy() / banner.Bounds().Dx()
	card := image.NewRGBA(image.Rect(0, 0, width, bannerHeight+112))

	draw.Draw(card, card.Bounds(), image.NewUniform(color.RGBA{24, 22, 18, 255}),
		image.Point{}, draw.Src)
	draw.CatmullRom.Scale(card, image.Rect(0, 0, width, bannerHeight),
		banner, banner.Bounds(), draw.Src, nil)

	avatar, err := fetchWelcomeAvatar(member.AvatarURL("128"))
	if err != nil {
		log.Printf("Could not load welcome avatar: %v", err)
	} else {
		draw.CatmullRom.Scale(card, image.Rect(20, bannerHeight+16, 100, bannerHeight+96),
			avatar, avatar.Bounds(), draw.Over, nil)
	}

	typeface, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}

	face, err := opentype.NewFace(typeface, &opentype.FaceOptions{Size: 30, DPI: 72})
	if err != nil {
		return nil, err
	}
	defer face.Close()

	text := font.Drawer{
		Dst:  card,
		Src:  image.NewUniform(color.RGBA{255, 235, 198, 255}),
		Face: face,
		Dot:  fixed.P(120, bannerHeight+46),
	}

	name := []rune(member.DisplayName())
	label := string(name)
	for len(name) > 0 && text.MeasureString(label).Ceil() > width-140 {
		name = name[:len(name)-1]
		label = string(name) + "…"
	}
	text.DrawString(label)

	if count > 0 {
		text.Dot = fixed.P(120, bannerHeight+84)
		text.DrawString(fmt.Sprintf("Member #%d", count))
	}

	var output bytes.Buffer
	if err := png.Encode(&output, card); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func fetchWelcomeAvatar(url string) (image.Image, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("avatar download returned HTTP %d", response.StatusCode)
	}

	avatar, _, err := image.Decode(response.Body)
	return avatar, err
}
